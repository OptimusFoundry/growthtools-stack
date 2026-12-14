package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stopRecorder records the order of the stop steps from many goroutines.
type stopRecorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *stopRecorder) record(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *stopRecorder) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.steps...)
}

func TestServer_StopOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		consumers int
		wantOrder []string
	}{
		{
			name:      "stops http, then cancels, then consumers, then publisher, then cleanup",
			consumers: 1,
			wantOrder: []string{"http", "cancel", "consumer-0", "publisher", "cleanup"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := &stopRecorder{}
			steps := stopSteps{
				HTTP:            func(context.Context) error { recorder.record("http"); return nil },
				Cancel:          func() { recorder.record("cancel") },
				Publisher:       func() { recorder.record("publisher") },
				PublisherWithin: time.Second,
				Cleanup:         func() { recorder.record("cleanup") },
			}
			steps.Consumers = []func(){func() { recorder.record("consumer-0") }}

			err := stopInOrder(context.Background(), steps)

			require.NoError(t, err)
			assert.Equal(t, tt.wantOrder, recorder.recorded())
		})
	}
}

func TestServer_StopContinuesAfterHTTPError(t *testing.T) {
	t.Parallel()

	errHTTPShutdown := errors.New("http shutdown failed")

	tests := []struct {
		name      string
		httpErr   error
		wantOrder []string
	}{
		{
			name:      "runs cancel, consumers, publisher and cleanup after the http step fails",
			httpErr:   errHTTPShutdown,
			wantOrder: []string{"http", "cancel", "consumer-0", "publisher", "cleanup"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorder := &stopRecorder{}
			steps := stopSteps{
				HTTP:            func(context.Context) error { recorder.record("http"); return tt.httpErr },
				Cancel:          func() { recorder.record("cancel") },
				Consumers:       []func(){func() { recorder.record("consumer-0") }},
				Publisher:       func() { recorder.record("publisher") },
				PublisherWithin: time.Second,
				Cleanup:         func() { recorder.record("cleanup") },
			}

			err := stopInOrder(context.Background(), steps)

			require.ErrorIs(t, err, tt.httpErr)
			assert.ErrorContains(t, err, "server forced to shutdown")
			assert.Equal(t, tt.wantOrder, recorder.recorded())
		})
	}
}

func TestServer_StopConsumersInParallel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "two consumer stops that wait for each other both return"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			firstArrived := make(chan struct{})
			secondArrived := make(chan struct{})
			// Each stop returns only after the other one has started, so a serial run never ends.
			firstStop := func() {
				close(firstArrived)
				<-secondArrived
			}
			secondStop := func() {
				close(secondArrived)
				<-firstArrived
			}
			steps := stopSteps{
				HTTP:            func(context.Context) error { return nil },
				Cancel:          func() {},
				Consumers:       []func(){firstStop, secondStop},
				Publisher:       func() {},
				PublisherWithin: time.Second,
				Cleanup:         func() {},
			}

			done := make(chan error, 1)
			go func() { done <- stopInOrder(context.Background(), steps) }()

			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("consumer stops did not run in parallel")
			}
		})
	}
}

func TestServer_StuckPublisherStopIsBounded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		publisherWithin time.Duration
		margin          time.Duration
	}{
		{name: "cleanup still runs when the publisher stop blocks", publisherWithin: 100 * time.Millisecond, margin: time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			recorder := &stopRecorder{}
			steps := stopSteps{
				HTTP:            func(context.Context) error { return nil },
				Cancel:          func() {},
				Publisher:       func() { <-release },
				PublisherWithin: tt.publisherWithin,
				Cleanup:         func() { recorder.record("cleanup") },
			}

			started := time.Now()
			err := stopInOrder(context.Background(), steps)
			elapsed := time.Since(started)

			require.NoError(t, err)
			assert.Equal(t, []string{"cleanup"}, recorder.recorded())
			assert.Less(t, elapsed, tt.publisherWithin+tt.margin)
		})
	}
}
