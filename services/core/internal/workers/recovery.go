package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
)

// RecoveryStore defines the store operations that the recovery sweep needs.
type RecoveryStore interface {
	TakeStalePendingPosts(ctx context.Context, staleBefore time.Time, limit int) ([]store.StalePost, error)
	TakeStalePlatformPosts(ctx context.Context, status string, staleBefore time.Time, limit int) ([]store.StalePlatformPost, error)
}

// RecoveryWorker sends the publish event again for rows that stay in a state too long.
type RecoveryWorker struct {
	store      RecoveryStore
	publisher  EventPublisher
	logger     *observability.Logger
	interval   time.Duration
	staleAfter time.Duration
	batchSize  int
}

// NewRecoveryWorker creates a recovery worker.
func NewRecoveryWorker(recoveryStore RecoveryStore, publisher EventPublisher, logger *observability.Logger) *RecoveryWorker {
	return &RecoveryWorker{
		store:      recoveryStore,
		publisher:  publisher,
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

func (w *RecoveryWorker) sweep(ctx context.Context) error {
	cutoff := time.Now().Add(-w.staleAfter)
	var errs []error

	pending, err := w.store.TakeStalePendingPosts(ctx, cutoff, w.batchSize)
	if err != nil {
		errs = append(errs, fmt.Errorf("failed to take stale pending posts: %w", err))
	}
	w.logTaken(ctx, store.PlatformPostStatusPending, len(pending))
	for _, post := range pending {
		w.send(ctx, "post.publish", post.ID, PublishEvent{PostID: post.ID, AccountID: post.AccountID},
			observability.Field{Key: "post_id", Value: post.ID.String()})
	}

	for _, state := range []struct{ status, topic string }{
		{store.PlatformPostStatusQueued, TopicPlatformPublishRequested},
		{store.PlatformPostStatusMediaReady, TopicPlatformPublishReady},
	} {
		rows, err := w.store.TakeStalePlatformPosts(ctx, state.status, cutoff, w.batchSize)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to take stale platform posts: %w", err))
		}
		w.logTaken(ctx, state.status, len(rows))
		for _, row := range rows {
			w.send(ctx, state.topic, row.ID, asyncEvent{PlatformPostID: row.ID, PostID: row.PostID, AccountID: row.AccountID},
				observability.Field{Key: "platform_post_id", Value: row.ID.String()},
				observability.Field{Key: "post_id", Value: row.PostID.String()})
		}
	}

	return errors.Join(errs...)
}

func (w *RecoveryWorker) logTaken(ctx context.Context, status string, count int) {
	if count == 0 {
		return
	}
	w.logger.Info(ctx, fmt.Sprintf("recovery took %d stale %s rows", count, status))
}

func (w *RecoveryWorker) send(ctx context.Context, topic string, id fmt.Stringer, payload any, fields ...observability.Field) {
	ctx = observability.WithFields(ctx, append(fields, observability.Field{Key: "event_type", Value: topic})...)
	if err := w.publisher.Publish(ctx, topic, id.String(), payload); err != nil {
		w.logger.Error(ctx, "failed to resend event", err)
	}
}

func (w *RecoveryWorker) Name() string { return "recovery-worker" }
