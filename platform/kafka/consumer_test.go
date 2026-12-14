package kafka

import (
	"context"
	"errors"
	"testing"
	"time"

	"meerkat/platform/observability"

	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestNewConsumer_StartOffset(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		startOffset int64
		want        int64
	}{
		{name: "zero StartOffset keeps reading from the first offset", startOffset: 0, want: kafka.FirstOffset},
		{name: "LastOffset is honoured so a live stream skips history", startOffset: LastOffset, want: kafka.LastOffset},
		{name: "explicit FirstOffset is kept", startOffset: kafka.FirstOffset, want: kafka.FirstOffset},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers:     []string{"localhost:9092"},
				Topic:       "test-topic",
				GroupID:     "test-group",
				StartOffset: tt.startOffset,
			}, observability.NewLogger())
			require.NotNil(t, c)

			assert.Equal(t, tt.want, c.cfg.StartOffset)
		})
	}
}

func TestNewConsumer_MaxWait(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		maxWait time.Duration
		want    time.Duration
	}{
		{name: "zero MaxWait defaults to DefaultMaxWait", maxWait: 0, want: 250 * time.Millisecond},
		{name: "explicit MaxWait is kept", maxWait: 2 * time.Second, want: 2 * time.Second},
		{name: "negative MaxWait defaults to DefaultMaxWait", maxWait: -time.Second, want: 250 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers: []string{"localhost:9092"},
				Topic:   "test-topic",
				GroupID: "test-group",
				MaxWait: tt.maxWait,
			}, observability.NewLogger())
			require.NotNil(t, c)

			assert.Equal(t, tt.want, c.cfg.MaxWait)
		})
	}
}

func TestNewConsumer_DoesNotOpenReader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		brokers []string
	}{
		{name: "reader stays nil and Close returns nil for an unreachable broker", brokers: []string{"localhost:1"}},
		{name: "reader stays nil and Close returns nil for a normal broker address", brokers: []string{"localhost:9092"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{
				Brokers: tt.brokers,
				Topic:   "test-topic",
				GroupID: "test-group",
			}, observability.NewLogger())
			require.NotNil(t, c)

			assert.Nil(t, c.reader)
			require.NoError(t, c.Close())
			assert.Nil(t, c.reader)
		})
	}
}

func newFetchConsumer(t *testing.T, rd reader) *Consumer {
	t.Helper()
	c := NewConsumer(ConsumerConfig{Brokers: []string{"localhost:9092"}, Topic: "t", GroupID: "g", Backoff: time.Millisecond}, observability.NewLogger())
	c.reader = rd
	return c
}

func TestNewConsumer_ReaderConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		cfg    ConsumerConfig
		assert func(t *testing.T, got kafka.ReaderConfig)
	}{
		{
			name: "defaults: DefaultMaxWait, FirstOffset, manual commit",
			cfg:  ConsumerConfig{Brokers: []string{"b:9092"}, Topic: "topic-a", GroupID: "group-a"},
			assert: func(t *testing.T, got kafka.ReaderConfig) {
				assert.Equal(t, DefaultMaxWait, got.MaxWait)
				assert.Equal(t, kafka.FirstOffset, got.StartOffset)
				assert.Equal(t, time.Duration(0), got.CommitInterval)
				assert.Equal(t, "topic-a", got.Topic)
				assert.Equal(t, "group-a", got.GroupID)
				assert.Equal(t, []string{"b:9092"}, got.Brokers)
			},
		},
		{
			name: "explicit MaxWait overrides the default",
			cfg:  ConsumerConfig{Topic: "topic-b", GroupID: "group-b", MaxWait: 2 * time.Second},
			assert: func(t *testing.T, got kafka.ReaderConfig) {
				assert.Equal(t, 2*time.Second, got.MaxWait)
				assert.Equal(t, "topic-b", got.Topic)
				assert.Equal(t, "group-b", got.GroupID)
			},
		},
		{
			name: "LastOffset is passed through",
			cfg:  ConsumerConfig{Topic: "topic-c", GroupID: "group-c", StartOffset: LastOffset},
			assert: func(t *testing.T, got kafka.ReaderConfig) {
				assert.Equal(t, kafka.LastOffset, got.StartOffset)
				assert.Equal(t, time.Duration(0), got.CommitInterval)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(tt.cfg, observability.NewLogger())
			require.NotNil(t, c)
			tt.assert(t, c.cfg)
		})
	}
}

func TestNewConsumer_Backoff(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		backoff time.Duration
		want    time.Duration
	}{
		{name: "zero Backoff uses FetchBackoff", backoff: 0, want: FetchBackoff},
		{name: "explicit Backoff is kept", backoff: time.Millisecond, want: time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := NewConsumer(ConsumerConfig{Backoff: tt.backoff}, observability.NewLogger())
			assert.Equal(t, tt.want, c.backoff)
		})
	}
}

func TestConsumer_Fetch(t *testing.T) {
	t.Parallel()

	want := kafka.Message{Topic: "t", Offset: 7, Value: []byte("v")}
	errFetch := errors.New("broker unavailable")

	tests := []struct {
		name    string
		setup   func(rd *Mockreader, cancel context.CancelFunc)
		preCtx  bool
		backoff time.Duration
		want    kafka.Message
		wantErr error
	}{
		{
			name: "returns the message on the first try",
			setup: func(rd *Mockreader, _ context.CancelFunc) {
				rd.EXPECT().FetchMessage(gomock.Any()).Return(want, nil).Times(1)
			},
			want: want,
		},
		{
			name: "retries after a fetch error and returns the next message",
			setup: func(rd *Mockreader, _ context.CancelFunc) {
				gomock.InOrder(
					rd.EXPECT().FetchMessage(gomock.Any()).Return(kafka.Message{}, errFetch),
					rd.EXPECT().FetchMessage(gomock.Any()).Return(want, nil),
				)
			},
			want: want,
		},
		{
			name:    "returns the ctx error without fetching when ctx is already cancelled",
			setup:   func(*Mockreader, context.CancelFunc) {},
			preCtx:  true,
			wantErr: context.Canceled,
		},
		{
			name:    "returns the ctx error when ctx is cancelled during a long backoff",
			backoff: time.Hour,
			setup: func(rd *Mockreader, cancel context.CancelFunc) {
				rd.EXPECT().FetchMessage(gomock.Any()).DoAndReturn(func(context.Context) (kafka.Message, error) {
					go cancel()
					return kafka.Message{}, errFetch
				}).Times(1)
			},
			wantErr: context.Canceled,
		},
		{
			name: "returns the ctx error when the fetch fails after ctx cancellation",
			setup: func(rd *Mockreader, cancel context.CancelFunc) {
				rd.EXPECT().FetchMessage(gomock.Any()).DoAndReturn(func(context.Context) (kafka.Message, error) {
					cancel()
					return kafka.Message{}, errFetch
				}).Times(1)
			},
			wantErr: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rd := NewMockreader(gomock.NewController(t))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.preCtx {
				cancel()
			}
			tt.setup(rd, cancel)

			c := newFetchConsumer(t, rd)
			if tt.backoff > 0 {
				c.backoff = tt.backoff
			}

			got, err := c.Fetch(ctx)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
