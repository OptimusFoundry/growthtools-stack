package workers

import (
	"context"
	"fmt"
	"time"

	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
)

// SchedulerStore defines store operations needed by the scheduler worker
type SchedulerStore interface {
	BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error)
	GetDueScheduledPosts(ctx context.Context, now time.Time) ([]store.Post, error)
	ClaimDueScheduledPost(ctx context.Context, accountID, id uuid.UUID, now time.Time) (status string, claimed bool, err error)
}

// SchedulerWorker polls for due scheduled posts and writes their publish events to the outbox
type SchedulerWorker struct {
	store    SchedulerStore
	writer   OutboxWriter
	logger   *observability.Logger
	interval time.Duration
}

// NewSchedulerWorker creates a new scheduler worker
func NewSchedulerWorker(schedulerStore SchedulerStore, writer OutboxWriter, logger *observability.Logger) *SchedulerWorker {
	return &SchedulerWorker{
		store:    schedulerStore,
		writer:   writer,
		logger:   logger,
		interval: 30 * time.Second,
	}
}

func (w *SchedulerWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.processScheduled(ctx); err != nil {
				w.logger.Error(ctx, "failed to process scheduled posts", err)
			}
		}
	}
}

func (w *SchedulerWorker) processScheduled(ctx context.Context) error {
	now := time.Now()
	posts, err := w.store.GetDueScheduledPosts(ctx, now)
	if err != nil {
		return fmt.Errorf("failed to get due scheduled posts: %w", err)
	}

	for _, post := range posts {
		postCtx := observability.WithFields(ctx,
			observability.Field{Key: "event_type", Value: "post.publish"},
			observability.Field{Key: "post_id", Value: post.ID.String()},
			observability.Field{Key: "account_id", Value: post.AccountID.String()},
		)
		if err := w.claimAndEnqueue(postCtx, post, now); err != nil {
			w.logger.Error(postCtx, fmt.Sprintf("failed to schedule post %s", post.ID), err)
		}
	}
	return nil
}

// claimAndEnqueue claims one due post and writes its post.publish event in one transaction.
func (w *SchedulerWorker) claimAndEnqueue(ctx context.Context, post store.Post, now time.Time) error {
	ctx, endSpan := startWorkSpan(ctx, "scheduler.publish")
	defer endSpan()

	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	status, claimed, err := w.store.ClaimDueScheduledPost(txCtx, post.AccountID, post.ID, now)
	if err != nil {
		return fmt.Errorf("claim due scheduled post: %w", err)
	}
	if claimed && status == store.PostStatusPublishing {
		err := w.writer.Insert(txCtx, outbox.Event{
			AccountID: post.AccountID,
			Topic:     topics.PostPublish,
			Type:      "post.publish",
			Key:       post.ID.String(),
			Payload:   PublishEvent{PostID: post.ID, AccountID: post.AccountID},
		})
		if err != nil {
			return fmt.Errorf("insert post.publish event: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit claim: %w", err)
	}
	return nil
}

func (w *SchedulerWorker) Name() string {
	return "scheduler-worker"
}
