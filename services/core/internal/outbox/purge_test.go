package outbox

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"meerkat/platform/observability"
)

func TestPurgeWorker_Purge(t *testing.T) {
	t.Parallel()

	errBoom := errors.New("boom")

	tests := []struct {
		name      string
		returns   []int64
		returnErr error
		wantCalls int
	}{
		{name: "repeats while a batch is full", returns: []int64{1000, 1000, 10}, wantCalls: 3},
		{name: "stops on short batch", returns: []int64{5}, wantCalls: 1},
		{name: "store error", returns: []int64{0}, returnErr: errBoom, wantCalls: 1},
		{name: "stops after a full batch followed by an error", returns: []int64{1000, 0}, returnErr: errBoom, wantCalls: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockStore := NewMockPurgeStore(ctrl)
			call := 0
			mockStore.EXPECT().PurgePublishedOutboxBatch(gomock.Any(), gomock.Any(), 1000).
				DoAndReturn(func(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
					want := time.Now().Add(-7 * 24 * time.Hour)
					assert.WithinDuration(t, want, cutoff, time.Second)
					deadline, ok := ctx.Deadline()
					assert.True(t, ok, "batch context has a timeout")
					assert.WithinDuration(t, time.Now().Add(30*time.Second), deadline, 2*time.Second)
					n := tt.returns[call]
					call++
					if tt.returnErr != nil && call == len(tt.returns) {
						return n, tt.returnErr
					}
					return n, nil
				}).Times(tt.wantCalls)

			NewPurgeWorker(mockStore, observability.NewLogger()).purge(context.Background())

			assert.Equal(t, tt.wantCalls, call)
		})
	}
}

func TestPurgeWorker_Start(t *testing.T) {
	t.Parallel()

	errBoom := errors.New("boom")

	tests := []struct {
		name     string
		firstErr error
	}{
		{name: "purges at start and on each tick"},
		{name: "error keeps running", firstErr: errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			twoCalls := make(chan struct{})
			ctrl := gomock.NewController(t)
			mockStore := NewMockPurgeStore(ctrl)
			mockStore.EXPECT().PurgePublishedOutboxBatch(gomock.Any(), gomock.Any(), 1000).
				DoAndReturn(func(context.Context, time.Time, int) (int64, error) {
					n := calls.Add(1)
					if n == 2 {
						close(twoCalls)
					}
					if n == 1 && tt.firstErr != nil {
						return 0, tt.firstErr
					}
					return 0, nil
				}).MinTimes(1)

			worker := NewPurgeWorker(mockStore, observability.NewLogger())
			worker.interval = time.Millisecond

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- worker.Start(ctx) }()

			select {
			case <-twoCalls:
			case err := <-done:
				require.FailNow(t, "Start returned before two purges", "err: %v", err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "fewer than two purges within 5 seconds")
			}

			cancel()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "Start did not return after cancel")
			}
			assert.GreaterOrEqual(t, calls.Load(), int32(2))
		})
	}
}

func TestPurgeWorker_Name(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
	}{
		{name: "returns the worker name", want: "outbox-purge-worker"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, NewPurgeWorker(NewMockPurgeStore(gomock.NewController(t)), observability.NewLogger()).Name())
		})
	}
}
