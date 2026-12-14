package workers

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"meerkat/platform/observability"
)

// Worker is an interface for background workers
type Worker interface {
	Start(ctx context.Context) error
	Name() string
}

// StopTimeout is the longest time that Stop waits for the workers.
const StopTimeout = 10 * time.Second

// Manager manages all background workers
type Manager struct {
	workers    []Worker
	logger     *observability.Logger
	stopWithin time.Duration

	mu      sync.Mutex
	started bool
	stopped bool
	done    chan struct{}
	running map[string]int
}

// NewManager creates a new worker manager
func NewManager(logger *observability.Logger) *Manager {
	return &Manager{
		logger:     logger,
		stopWithin: StopTimeout,
		done:       make(chan struct{}),
		running:    make(map[string]int),
	}
}

// Stop waits until StartAll returned, at most stopWithin. The caller cancels
// the context of StartAll first.
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.started {
		m.stopped = true
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	timer := time.NewTimer(m.stopWithin)
	defer timer.Stop()
	select {
	case <-m.done:
	case <-timer.C:
		m.mu.Lock()
		names := make([]string, 0, len(m.running))
		for name := range m.running {
			names = append(names, name)
		}
		m.mu.Unlock()
		sort.Strings(names)
		ctx := observability.WithFields(context.Background(),
			observability.Field{Key: "workers", Value: strings.Join(names, ",")},
		)
		m.logger.Warn(ctx, "workers still running after stop timeout")
	}
}

// Register adds a worker to the manager
func (m *Manager) Register(w Worker) {
	m.workers = append(m.workers, w)
}

// StartAll starts all registered workers in goroutines. It returns after ctx
// ended and each worker returned.
func (m *Manager) StartAll(ctx context.Context) {
	m.mu.Lock()
	if m.stopped || m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	for _, w := range m.workers {
		m.running[w.Name()]++
	}
	m.mu.Unlock()
	defer close(m.done)

	var wg sync.WaitGroup
	for _, w := range m.workers {
		wg.Add(1)
		go func(worker Worker) {
			defer wg.Done()
			defer func() {
				m.mu.Lock()
				m.running[worker.Name()]--
				if m.running[worker.Name()] <= 0 {
					delete(m.running, worker.Name())
				}
				m.mu.Unlock()
			}()
			m.logger.Info(ctx, "starting worker: "+worker.Name())
			if err := worker.Start(ctx); err != nil && !errors.Is(err, context.Canceled) {
				m.logger.Error(ctx, "worker "+worker.Name()+" stopped with error", err)
			}
		}(w)
	}

	<-ctx.Done()
	m.logger.Info(ctx, "shutting down all workers")
	wg.Wait()
}
