package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"meerkat/platform/observability"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

// holdingWorker is a Worker that ignores the cancel until its release channel closes.
// With releaseOnCancel it returns at once after the cancel.
type holdingWorker struct {
	name            string
	releaseOnCancel bool
	release         chan struct{}
	entered         chan struct{}
	starts          atomic.Int32
}

func newHoldingWorker(name string, releaseOnCancel bool) *holdingWorker {
	return &holdingWorker{
		name:            name,
		releaseOnCancel: releaseOnCancel,
		release:         make(chan struct{}),
		entered:         make(chan struct{}),
	}
}

func (w *holdingWorker) Name() string { return w.name }

func (w *holdingWorker) Start(ctx context.Context) error {
	w.starts.Add(1)
	close(w.entered)
	<-ctx.Done()
	if w.releaseOnCancel {
		return nil
	}
	<-w.release
	return nil
}

// releaseOnce lets the worker return. A test calls it from t.Cleanup, so that a failed test
// leaves no goroutine behind.
func (w *holdingWorker) releaseOnce() {
	select {
	case <-w.release:
	default:
		close(w.release)
	}
}

// lockedLogBuffer is a buffer that the logger and the test can use from two goroutines.
type lockedLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedLogBuffer) lines() [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Split(bytes.TrimSpace(append([]byte(nil), b.buffer.Bytes()...)), []byte("\n"))
}

func logEntries(logBuffer *lockedLogBuffer, level string) []map[string]any {
	var entries []map[string]any
	for _, line := range logBuffer.lines() {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		if entry["level"] == level {
			entries = append(entries, entry)
		}
	}
	return entries
}

func warnEntries(logBuffer *lockedLogBuffer) []map[string]any {
	return logEntries(logBuffer, "warn")
}

// failingWorker returns its error at once and counts its starts.
type failingWorker struct {
	name   string
	err    error
	starts atomic.Int32
}

func (w *failingWorker) Name() string { return w.name }

func (w *failingWorker) Start(context.Context) error {
	w.starts.Add(1)
	return w.err
}

func waitClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not finish within 2s", what)
	}
}

func TestManager_StopWaitsForWorker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		releaseOnCancel bool
	}{
		{name: "Stop returns only after the worker that ignores the cancel returned", releaseOnCancel: false},
		{name: "Stop returns at once when the worker returns on the cancel", releaseOnCancel: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			busyWorker := newHoldingWorker("busy-worker", tt.releaseOnCancel)
			t.Cleanup(busyWorker.releaseOnce)
			logBuffer := &lockedLogBuffer{}
			manager := NewManager(observability.NewLoggerTo(logBuffer, zapcore.InfoLevel))
			manager.Register(busyWorker)

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			startAllDone := make(chan struct{})
			go func() {
				defer close(startAllDone)
				manager.StartAll(ctx)
			}()
			waitClosed(t, busyWorker.entered, "worker start")
			cancel()

			stopDone := make(chan struct{})
			go func() {
				defer close(stopDone)
				manager.Stop()
			}()

			if !tt.releaseOnCancel {
				// A negative check needs a short wait; the release below is the signal.
				select {
				case <-stopDone:
					t.Fatal("Stop returned before the worker returned")
				case <-time.After(50 * time.Millisecond):
				}
				busyWorker.releaseOnce()
			}

			waitClosed(t, stopDone, "Stop")
			select {
			case <-startAllDone:
			default:
				t.Fatal("StartAll had not returned when Stop returned")
			}
			assert.Empty(t, warnEntries(logBuffer), "no still-running warning when the worker returned in time")
		})
	}
}

func TestManager_StopIsBounded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		stopWithin  time.Duration
		wantRunning string
		wantStopped string
	}{
		{
			name:        "Stop returns after the limit and names only the worker that still runs",
			stopWithin:  50 * time.Millisecond,
			wantRunning: "stuck-worker",
			wantStopped: "clean-worker",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stuckWorker := newHoldingWorker(tt.wantRunning, false)
			t.Cleanup(stuckWorker.releaseOnce)
			cleanWorker := newHoldingWorker(tt.wantStopped, true)
			logBuffer := &lockedLogBuffer{}
			manager := NewManager(observability.NewLoggerTo(logBuffer, zapcore.InfoLevel))
			manager.stopWithin = tt.stopWithin
			manager.Register(stuckWorker)
			manager.Register(cleanWorker)

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go manager.StartAll(ctx)
			waitClosed(t, stuckWorker.entered, "stuck worker start")
			waitClosed(t, cleanWorker.entered, "clean worker start")
			cancel()

			stopDone := make(chan struct{})
			startedAt := time.Now()
			go func() {
				defer close(stopDone)
				manager.Stop()
			}()
			waitClosed(t, stopDone, "Stop")
			elapsed := time.Since(startedAt)

			assert.GreaterOrEqual(t, elapsed, tt.stopWithin, "Stop waits for the limit")
			assert.Less(t, elapsed, 2*time.Second, "Stop does not wait for ever")

			var warnings []map[string]any
			for _, line := range logBuffer.lines() {
				var entry map[string]any
				if err := json.Unmarshal(line, &entry); err != nil {
					continue
				}
				if entry["level"] == "warn" {
					warnings = append(warnings, entry)
				}
			}
			require.Len(t, warnings, 1, "one warning")
			runningWorkers := fmt.Sprint(warnings[0]["workers"])
			assert.Contains(t, runningWorkers, tt.wantRunning)
			assert.NotContains(t, runningWorkers, tt.wantStopped)
		})
	}
}

func TestManager_StopBeforeStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Stop before StartAll returns at once and the later StartAll starts no worker"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idleWorker := newHoldingWorker("idle-worker", true)
			manager := NewManager(observability.NewLogger())
			manager.Register(idleWorker)

			stopDone := make(chan struct{})
			go func() {
				defer close(stopDone)
				manager.Stop()
			}()
			waitClosed(t, stopDone, "Stop before StartAll")

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			startAllDone := make(chan struct{})
			go func() {
				defer close(startAllDone)
				manager.StartAll(ctx)
			}()
			waitClosed(t, startAllDone, "StartAll after Stop")

			assert.Equal(t, int32(0), idleWorker.starts.Load(), "the worker never started")

			secondStopDone := make(chan struct{})
			go func() {
				defer close(secondStopDone)
				manager.Stop()
			}()
			waitClosed(t, secondStopDone, "second Stop")
		})
	}
}

var errWorkerBroken = errors.New("worker broken")

func TestManager_StartAllWorkerErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		workerErr  error
		wantErrors int
	}{
		{name: "a sentinel error of a worker is logged once", workerErr: errWorkerBroken, wantErrors: 1},
		{name: "a wrapped Canceled error of a worker is not logged", workerErr: fmt.Errorf("stopped: %w", context.Canceled), wantErrors: 0},
		{name: "a nil error of a worker is not logged", workerErr: nil, wantErrors: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worker := &failingWorker{name: "failing-worker", err: tt.workerErr}
			logBuffer := &lockedLogBuffer{}
			manager := NewManager(observability.NewLoggerTo(logBuffer, zapcore.InfoLevel))
			manager.Register(worker)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			startAllDone := make(chan struct{})
			go func() {
				defer close(startAllDone)
				manager.StartAll(ctx)
			}()
			waitClosed(t, startAllDone, "StartAll")

			assert.Len(t, logEntries(logBuffer, "error"), tt.wantErrors)
			assert.Equal(t, int32(1), worker.starts.Load())

			secondStartDone := make(chan struct{})
			go func() {
				defer close(secondStartDone)
				manager.StartAll(ctx)
			}()
			waitClosed(t, secondStartDone, "second StartAll")
			assert.Equal(t, int32(1), worker.starts.Load(), "a second StartAll starts no worker again")
		})
	}
}
