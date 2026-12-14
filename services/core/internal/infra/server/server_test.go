package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/bootstrap"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/workers"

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
				ConsumersWithin: time.Second,
				CleanupWithin:   time.Second,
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
				ConsumersWithin: time.Second,
				CleanupWithin:   time.Second,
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
				ConsumersWithin: time.Second,
				CleanupWithin:   time.Second,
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
				ConsumersWithin: time.Second,
				CleanupWithin:   time.Second,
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

func TestStopInOrder_StuckStepIsBounded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		stuckStep string
		wantOrder []string
	}{
		{
			name:      "runs publisher and cleanup when the consumers step blocks",
			stuckStep: "consumers",
			wantOrder: []string{"http", "cancel", "timeout:consumers", "publisher", "cleanup"},
		},
		{
			name:      "runs cleanup when the publisher step blocks",
			stuckStep: "publisher",
			wantOrder: []string{"http", "cancel", "consumer-0", "timeout:publisher", "cleanup"},
		},
		{
			name:      "returns when the cleanup step blocks",
			stuckStep: "cleanup",
			wantOrder: []string{"http", "cancel", "consumer-0", "publisher", "timeout:cleanup"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			recorder := &stopRecorder{}
			stepOrBlock := func(step string) func() {
				return func() {
					if step == tt.stuckStep {
						<-release
						return
					}
					recorder.record(step)
				}
			}
			steps := stopSteps{
				HTTP:   func(context.Context) error { recorder.record("http"); return nil },
				Cancel: func() { recorder.record("cancel") },
				Consumers: []func(){func() {
					if tt.stuckStep == "consumers" {
						<-release
						return
					}
					recorder.record("consumer-0")
				}},
				ConsumersWithin: 50 * time.Millisecond,
				Publisher:       stepOrBlock("publisher"),
				PublisherWithin: 50 * time.Millisecond,
				Cleanup:         stepOrBlock("cleanup"),
				CleanupWithin:   50 * time.Millisecond,
				OnTimeout:       func(step string) { recorder.record("timeout:" + step) },
			}

			done := make(chan error, 1)
			go func() { done <- stopInOrder(context.Background(), steps) }()

			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				require.FailNow(t, "stopInOrder did not return while a step was stuck")
			}
			assert.Equal(t, tt.wantOrder, recorder.recorded())
		})
	}
}

func TestStopBounds_FitTaskStop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		max  time.Duration
	}{
		{name: "the four limits sum to less than the 30 second task stop", max: 30 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sum := httpShutdownTimeout + consumersStopBound + publisherStopBound + cleanupStopBound

			assert.Greater(t, sum, time.Duration(0))
			assert.Less(t, sum, tt.max)
			assert.Greater(t, consumersStopBound, workers.StopTimeout)
		})
	}
}

// blockingWorker is in the middle of its work after the context ended, until release closes.
type blockingWorker struct {
	working chan struct{}
	release chan struct{}
}

func (w *blockingWorker) Name() string { return "blocking-worker" }

func (w *blockingWorker) Start(ctx context.Context) error {
	close(w.working)
	<-ctx.Done()
	<-w.release
	return nil
}

func TestServer_ShutdownWaitsForTimerWorker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "returns nil only after the worker in the middle of its work returned"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			logger := observability.NewLogger()
			manager := workers.NewManager(logger)
			worker := &blockingWorker{working: make(chan struct{}), release: make(chan struct{})}
			manager.Register(worker)
			deps := &bootstrap.Dependencies{WorkerManager: manager}
			cfg := &config.Config{Deployables: []config.Deployable{config.DeployWorkers}}

			var timerComponent platformbootstrap.Component
			for _, component := range startSet(cfg, deps) {
				if component.Name == "timer-workers" {
					timerComponent = component
				}
			}
			require.NotNil(t, timerComponent.Start, "startSet gives the component timer-workers")

			workCtx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			require.NoError(t, platformbootstrap.StartAll(workCtx, logger, []platformbootstrap.Component{timerComponent}))
			select {
			case <-worker.working:
			case <-time.After(5 * time.Second):
				require.FailNow(t, "the timer worker did not start")
			}

			srv := New(cfg, deps, logger)
			srv.cancel = cancel
			srv.components = []platformbootstrap.Component{timerComponent}
			srv.httpServer = &http.Server{}

			done := make(chan error, 1)
			go func() { done <- srv.Shutdown(context.Background()) }()

			select {
			case err := <-done:
				require.FailNow(t, "Shutdown returned before the worker finished", "error: %v", err)
			case <-time.After(300 * time.Millisecond):
			}

			close(worker.release)
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "Shutdown did not return after the worker finished")
			}
		})
	}
}
