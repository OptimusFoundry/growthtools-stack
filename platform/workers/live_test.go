package workers

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"meerkat/platform/observability"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestLive_Start(t *testing.T) {
	t.Parallel()

	good, err := json.Marshal(EventMessage{ID: "evt-1", Type: "transcript"})
	require.NoError(t, err)

	tests := []struct {
		name        string
		payloads    [][]byte
		procErr     error
		wantProcess int
		wantCommit  int
	}{
		{name: "decodable message is processed then committed", payloads: [][]byte{good}, wantProcess: 1, wantCommit: 1},
		{name: "process error is not committed", payloads: [][]byte{good}, procErr: errors.New("boom"), wantProcess: 1},
		{name: "unmarshal failure is committed without processing", payloads: [][]byte{[]byte("{not json")}, wantCommit: 1},
		{name: "fetch ctx error returns nil", payloads: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).Return(tt.procErr).Times(tt.wantProcess)

			src := NewMocksource(ctrl)
			calls := 0
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(context.Context) (kafkago.Message, error) {
				defer func() { calls++ }()
				if calls < len(tt.payloads) {
					return kafkago.Message{Topic: "t", Value: tt.payloads[calls]}, nil
				}
				return kafkago.Message{}, context.Canceled
			}).Times(len(tt.payloads) + 1)
			src.EXPECT().CommitMessages(gomock.Any(), gomock.Any()).Return(nil).Times(tt.wantCommit)
			src.EXPECT().Close().Return(nil).Times(1)

			l := NewLive(LiveConfig{}, proc, observability.NewLogger())
			l.src = src

			require.NoError(t, l.Start(context.Background()))
		})
	}
}

func TestLive_Start_SetsPartitionAndOffset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value []byte
	}{
		{name: "processor sees the message partition and offset", value: []byte(`{"id":"evt-1","type":"transcript"}`)},
		{name: "payload keys do not override the message position", value: []byte(`{"id":"evt-1","type":"transcript","partition":9,"offset":99}`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			var got EventMessage
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, event EventMessage) error {
				got = event
				return nil
			}).Times(1)

			src := NewMocksource(ctrl)
			calls := 0
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(context.Context) (kafkago.Message, error) {
				defer func() { calls++ }()
				if calls == 0 {
					return kafkago.Message{Topic: "t", Partition: 2, Offset: 41, Value: tt.value}, nil
				}
				return kafkago.Message{}, context.Canceled
			}).Times(2)
			src.EXPECT().CommitMessages(gomock.Any(), gomock.Any()).Return(nil).Times(1)
			src.EXPECT().Close().Return(nil).Times(1)

			l := NewLive(LiveConfig{}, proc, observability.NewLogger())
			l.src = src

			require.NoError(t, l.Start(context.Background()))
			assert.Equal(t, "evt-1", got.ID)
			assert.Equal(t, 2, got.Partition)
			assert.Equal(t, int64(41), got.Offset)
		})
	}
}

func TestLive_Start_ProcessBeforeCommit(t *testing.T) {
	t.Parallel()

	good, err := json.Marshal(EventMessage{ID: "evt-1", Type: "transcript"})
	require.NoError(t, err)

	tests := []struct {
		name string
		want []string
	}{
		{name: "process runs before commit", want: []string{"process", "commit"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			var order []string
			proc := NewMockEventProcessor(ctrl)
			proc.EXPECT().Process(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, EventMessage) error {
				order = append(order, "process")
				return nil
			}).Times(1)

			src := NewMocksource(ctrl)
			calls := 0
			src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(context.Context) (kafkago.Message, error) {
				calls++
				if calls == 1 {
					return kafkago.Message{Value: good}, nil
				}
				return kafkago.Message{}, context.Canceled
			}).Times(2)
			src.EXPECT().CommitMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, ...kafkago.Message) error {
				order = append(order, "commit")
				return nil
			}).Times(1)
			src.EXPECT().Close().Return(nil).Times(1)

			l := NewLive(LiveConfig{}, proc, observability.NewLogger())
			l.src = src

			require.NoError(t, l.Start(context.Background()))
			assert.Equal(t, tt.want, order)
		})
	}
}

func TestLive_Stop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T, ctrl *gomock.Controller)
	}{
		{
			name: "Stop before Start runs OnStop once and a later Start returns nil without touching the source",
			run: func(t *testing.T, ctrl *gomock.Controller) {
				var stops int
				l := NewLive(LiveConfig{OnStop: func() { stops++ }}, NewMockEventProcessor(ctrl), observability.NewLogger())
				l.src = NewMocksource(ctrl)

				l.Stop()
				l.Stop()

				require.NoError(t, l.Start(context.Background()))
				assert.Equal(t, 1, stops)
			},
		},
		{
			name: "Stop on a zero-value Live is safe and idempotent",
			run: func(t *testing.T, _ *gomock.Controller) {
				l := &Live{}

				assert.NotPanics(t, func() {
					l.Stop()
					l.Stop()
				})
			},
		},
		{
			name: "OnStop runs after the source is closed",
			run: func(t *testing.T, ctrl *gomock.Controller) {
				var mu sync.Mutex
				var order []string
				record := func(s string) {
					mu.Lock()
					defer mu.Unlock()
					order = append(order, s)
				}

				fetching := make(chan struct{})
				src := NewMocksource(ctrl)
				src.EXPECT().Fetch(gomock.Any()).DoAndReturn(func(ctx context.Context) (kafkago.Message, error) {
					close(fetching)
					<-ctx.Done()
					return kafkago.Message{}, ctx.Err()
				}).Times(1)
				src.EXPECT().Close().DoAndReturn(func() error {
					record("close")
					return nil
				}).Times(1)

				l := NewLive(LiveConfig{OnStop: func() { record("onstop") }}, NewMockEventProcessor(ctrl), observability.NewLogger())
				l.src = src

				errCh := make(chan error, 1)
				go func() { errCh <- l.Start(context.Background()) }()

				<-fetching
				l.Stop()

				select {
				case err := <-errCh:
					require.NoError(t, err)
				case <-time.After(3 * time.Second):
					t.Fatal("Start did not return after Stop")
				}
				mu.Lock()
				defer mu.Unlock()
				assert.Equal(t, []string{"close", "onstop"}, order)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t, gomock.NewController(t))
		})
	}
}
