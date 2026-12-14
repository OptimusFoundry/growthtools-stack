package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
)

// RecoveryStore defines the store operations that the recovery sweep needs.
type RecoveryStore interface {
	BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error)
	TakeStalePendingPosts(ctx context.Context, staleBefore time.Time, limit int) ([]store.StalePost, error)
	TakeStalePlatformPosts(ctx context.Context, status string, staleBefore time.Time, limit int) ([]store.StalePlatformPost, error)
}

// RecoveryWorker writes the publish event again for rows that stay in a state too long.
type RecoveryWorker struct {
	store      RecoveryStore
	writer     OutboxWriter
	logger     *observability.Logger
	interval   time.Duration
	staleAfter time.Duration
	batchSize  int
}

// NewRecoveryWorker creates a recovery worker.
func NewRecoveryWorker(recoveryStore RecoveryStore, writer OutboxWriter, logger *observability.Logger) *RecoveryWorker {
	return &RecoveryWorker{
		store:      recoveryStore,
		writer:     writer,
		logger:     logger,
		interval:   time.Minute,
		staleAfter: 10 * time.Minute,
		batchSize:  50,
	}
}

func (w *RecoveryWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.sweep(ctx); err != nil {
				w.logger.Error(ctx, "recovery sweep failed", err)
			}
		}
	}
}

// sweep runs the three takes. Each take and its events commit in one transaction.
func (w *RecoveryWorker) sweep(ctx context.Context) error {
	staleBefore := time.Now().Add(-w.staleAfter)
	return errors.Join(
		w.takePending(ctx, staleBefore),
		w.takePlatform(ctx, store.PlatformPostStatusQueued, topics.PlatformPublishRequested, "platform.publish.requested", staleBefore),
		w.takePlatform(ctx, store.PlatformPostStatusMediaReady, topics.PlatformPublishReady, "platform.publish.ready", staleBefore),
	)
}

func (w *RecoveryWorker) takePending(ctx context.Context, staleBefore time.Time) error {
	ctx, endSpan := startWorkSpan(ctx, "recovery.sweep")
	defer endSpan()

	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for pending take: %w", err)
	}
	defer tx.Rollback()

	rows, err := w.store.TakeStalePendingPosts(txCtx, staleBefore, w.batchSize)
	if err != nil {
		return fmt.Errorf("take stale pending posts: %w", err)
	}
	for _, row := range rows {
		err := w.writer.Insert(txCtx, outbox.Event{
			AccountID: row.AccountID,
			Topic:     topics.PostPublish,
			Type:      "post.publish",
			Key:       row.ID.String(),
			Payload:   PublishEvent{PostID: row.ID, AccountID: row.AccountID},
		})
		if err != nil {
			return fmt.Errorf("insert post.publish recovery event for post %s: %w", row.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit pending take: %w", err)
	}
	return nil
}

func (w *RecoveryWorker) takePlatform(ctx context.Context, status, topic, eventType string, staleBefore time.Time) error {
	ctx, endSpan := startWorkSpan(ctx, "recovery.sweep")
	defer endSpan()

	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for %s take: %w", status, err)
	}
	defer tx.Rollback()

	rows, err := w.store.TakeStalePlatformPosts(txCtx, status, staleBefore, w.batchSize)
	if err != nil {
		return fmt.Errorf("take stale %s platform posts: %w", status, err)
	}
	for _, row := range rows {
		err := w.writer.Insert(txCtx, outbox.Event{
			AccountID: row.AccountID,
			Topic:     topic,
			Type:      eventType,
			Key:       row.ID.String(),
			Payload:   asyncEvent{PlatformPostID: row.ID, PostID: row.PostID, AccountID: row.AccountID},
		})
		if err != nil {
			return fmt.Errorf("insert %s recovery event for platform post %s: %w", eventType, row.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s take: %w", status, err)
	}
	return nil
}

func (w *RecoveryWorker) Name() string { return "recovery-worker" }
