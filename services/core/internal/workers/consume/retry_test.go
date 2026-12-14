package consume

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	platformmetrics "meerkat/platform/observability/metrics"
	"meerkat/platform/workers"
	coremetrics "meerkat/services/core/internal/infra/observability/metrics"
)

type fakeProcessor struct {
	name    string
	handler func(ctx context.Context, call int) error

	mu    sync.Mutex
	calls int
}

func (f *fakeProcessor) Process(ctx context.Context, event workers.EventMessage) error {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()
	return f.handler(ctx, call)
}

func (f *fakeProcessor) Name() string { return f.name }

func (f *fakeProcessor) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type hookCall struct {
	event kafka.EventMessage
	err   error
}

type hookRecorder struct {
	mu    sync.Mutex
	calls []hookCall
}

func (h *hookRecorder) record(_ context.Context, event kafka.EventMessage, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, hookCall{event: event, err: err})
}

func (h *hookRecorder) snapshot() []hookCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hookCall(nil), h.calls...)
}

func TestWithRetry_Process(t *testing.T) {
	t.Parallel()

	errTemporary := errors.New("temporary failure")
	event := kafka.EventMessage{ID: "evt-1", Type: "x.y", AccountID: "acc-1"}

	tests := []struct {
		name           string
		waits          []time.Duration
		preCancel      bool
		nilMetricsHook bool
		hookPanics     bool
		// handler gets the context, the 1-based call number and the cancel func of the context.
		handler func(ctx context.Context, call int, cancel context.CancelFunc) error
		// moreHandlers run as further passes of the same case with the same expectations.
		moreHandlers   []func(ctx context.Context, call int, cancel context.CancelFunc) error
		moreCalls      []int
		wantErr        error
		wantCalls      int
		wantMetric     bool
		wantHookCalls  int
		wantHookErr    error
		wantPanicError bool
		wantWithin     time.Duration
	}{
		{
			name:  "handler fails twice then succeeds",
			waits: []time.Duration{0, 0},
			handler: func(_ context.Context, call int, _ context.CancelFunc) error {
				if call < 3 {
					return errTemporary
				}
				return nil
			},
			wantCalls: 3,
		},
		{
			name:      "exhausted",
			waits:     []time.Duration{0, 0},
			handler:   func(context.Context, int, context.CancelFunc) error { return errTemporary },
			wantCalls: 3, wantMetric: true, wantHookCalls: 1, wantHookErr: errTemporary,
		},
		{
			name:  "malformed_and_done",
			waits: []time.Duration{0, 0},
			handler: func(context.Context, int, context.CancelFunc) error {
				return fmt.Errorf("decode: %w", ErrMalformed)
			},
			moreHandlers: []func(context.Context, int, context.CancelFunc) error{
				func(context.Context, int, context.CancelFunc) error {
					return fmt.Errorf("commit: %w", ErrAlreadyDone)
				},
			},
			wantCalls: 1,
		},
		{
			name:      "context_ended_at_entry",
			waits:     []time.Duration{0, 0},
			preCancel: true,
			handler:   func(context.Context, int, context.CancelFunc) error { return nil },
			wantErr:   context.Canceled, wantCalls: 0,
		},
		{
			name:  "context_ended_during_wait",
			waits: []time.Duration{time.Hour, time.Hour},
			handler: func(_ context.Context, _ int, cancel context.CancelFunc) error {
				cancel()
				return errTemporary
			},
			wantErr: context.Canceled, wantCalls: 1, wantWithin: time.Second,
		},
		{
			name:  "context_ended_by_handler",
			waits: []time.Duration{0, 0},
			handler: func(_ context.Context, _ int, cancel context.CancelFunc) error {
				cancel()
				return errors.New("failed because of the stop")
			},
			wantErr: context.Canceled, wantCalls: 1,
		},
		{
			name:  "panic_is_not_retried",
			waits: []time.Duration{0, 0},
			handler: func(_ context.Context, call int, _ context.CancelFunc) error {
				if call == 1 {
					panic("boom")
				}
				return nil
			},
			wantCalls: 1, wantMetric: true, wantHookCalls: 1, wantPanicError: true,
		},
		{
			name:  "panic_on_second_try",
			waits: []time.Duration{0, 0},
			handler: func(_ context.Context, call int, _ context.CancelFunc) error {
				if call == 1 {
					return errTemporary
				}
				panic("boom")
			},
			wantCalls: 2, wantMetric: true, wantHookCalls: 1, wantPanicError: true,
		},
		{
			name:       "hook_panics",
			waits:      []time.Duration{0, 0},
			hookPanics: true,
			handler:    func(context.Context, int, context.CancelFunc) error { return errTemporary },
			wantCalls:  3, wantMetric: true, wantHookCalls: 1, wantHookErr: errTemporary,
		},
		{
			name:           "nil_metrics_and_hook",
			waits:          []time.Duration{0, 0},
			nilMetricsHook: true,
			handler:        func(context.Context, int, context.CancelFunc) error { return errTemporary },
			moreHandlers: []func(context.Context, int, context.CancelFunc) error{
				func(context.Context, int, context.CancelFunc) error { panic("boom") },
			},
			wantCalls: 3,
			moreCalls: []int{1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			handlers := append([]func(context.Context, int, context.CancelFunc) error{tt.handler}, tt.moreHandlers...)
			for pass, handler := range handlers {
				wantCalls := tt.wantCalls
				if pass > 0 && len(tt.moreCalls) >= pass {
					wantCalls = tt.moreCalls[pass-1]
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tt.preCancel {
					cancel()
				}

				registry, metricsKit := platformmetrics.NewTest()
				recorder := &hookRecorder{}
				processor := &fakeProcessor{name: "x", handler: func(ctx context.Context, call int) error {
					return handler(ctx, call, cancel)
				}}

				cfg := RetryConfig{
					Group:   "grp",
					Topic:   "topic",
					Waits:   tt.waits,
					Metrics: registry,
					Logger:  observability.NewLogger(),
					OnExhausted: func(ctx context.Context, event kafka.EventMessage, err error) {
						recorder.record(ctx, event, err)
						if tt.hookPanics {
							panic("hook boom")
						}
					},
				}
				if tt.nilMetricsHook {
					cfg.Metrics = nil
					cfg.OnExhausted = nil
				}

				wrapped := WithRetry(processor, cfg)

				start := time.Now()
				err := wrapped.Process(ctx, event)
				elapsed := time.Since(start)

				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				} else {
					require.NoError(t, err)
				}
				assert.Equal(t, wantCalls, processor.callCount())
				if tt.wantWithin > 0 {
					assert.Less(t, elapsed, tt.wantWithin)
				}

				if !tt.nilMetricsHook {
					value, found := metricsKit.Value(t, coremetrics.ConsumerRetriesExhausted, coremetrics.Group("grp"))
					if tt.wantMetric {
						require.True(t, found, "metric point must exist")
						assert.Equal(t, float64(1), value)
					} else {
						assert.False(t, found, "no metric point expected")
						assert.Empty(t, metricsKit.Collect(t))
					}

					hookCalls := recorder.snapshot()
					require.Len(t, hookCalls, tt.wantHookCalls)
					if tt.wantHookCalls == 1 {
						assert.Equal(t, event, hookCalls[0].event)
						if tt.wantHookErr != nil {
							require.ErrorIs(t, hookCalls[0].err, tt.wantHookErr)
						}
						if tt.wantPanicError {
							var panicErr observability.PanicError
							require.ErrorAs(t, hookCalls[0].err, &panicErr)
						}
					}
				}
			}
		})
	}
}

func TestWithRetry_Name(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		procName string
	}{
		{name: "returns the name of the wrapped processor", procName: "x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			processor := &fakeProcessor{name: tt.procName, handler: func(context.Context, int) error { return nil }}
			wrapped := WithRetry(processor, RetryConfig{Group: "g", Topic: "t", Logger: observability.NewLogger()})

			assert.Equal(t, tt.procName, wrapped.Name())
		})
	}
}
