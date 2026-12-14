//go:generate go run go.uber.org/mock/mockgen@latest -source=purge.go -destination=mocks_purge_test.go -package=outbox

package outbox

import (
	"context"
	"time"

	"meerkat/platform/observability"
)

// PurgeStore defines the store operation that the purge worker needs.
type PurgeStore interface {
	PurgePublishedOutboxBatch(ctx context.Context, cutoff time.Time, batchSize int) (int64, error)
}

// PurgeWorker deletes outbox rows that were sent more than the retention ago.
type PurgeWorker struct {
	store        PurgeStore
	logger       *observability.Logger
	interval     time.Duration
	retention    time.Duration
	batchSize    int
	batchTimeout time.Duration
}

// NewPurgeWorker creates a purge worker.
func NewPurgeWorker(store PurgeStore, logger *observability.Logger) *PurgeWorker {
	return &PurgeWorker{
		store:        store,
		logger:       logger,
		interval:     time.Hour,
		retention:    7 * 24 * time.Hour,
		batchSize:    1000,
		batchTimeout: 30 * time.Second,
	}
}

func (w *PurgeWorker) Name() string { return "outbox-purge-worker" }

// Start purges at once and then on each tick. It returns nil when ctx ends.
func (w *PurgeWorker) Start(ctx context.Context) error {
	w.purge(ctx)

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			w.purge(ctx)
		}
	}
}

func (w *PurgeWorker) purge(ctx context.Context) {
	ctx = observability.WithFields(ctx, observability.Field{Key: "worker", Value: w.Name()})
	cutoff := time.Now().Add(-w.retention)

	var total int64
	for {
		batchCtx, cancel := context.WithTimeout(ctx, w.batchTimeout)
		n, err := w.store.PurgePublishedOutboxBatch(batchCtx, cutoff, w.batchSize)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				w.logger.Error(ctx, "purge published outbox rows", err)
			}
			break
		}
		total += n
		if n < int64(w.batchSize) {
			break
		}
	}

	if total > 0 {
		w.logger.Info(observability.WithFields(ctx, observability.Field{Key: "deleted", Value: total}), "purged published outbox rows")
	}
}
