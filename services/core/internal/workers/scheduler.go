package workers

import (
	"context"
	"fmt"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
)

// SchedulerStore defines store operations needed by the scheduler worker
type SchedulerStore interface {
	GetDueScheduledPosts(ctx context.Context, now time.Time) ([]store.Post, error)
	ClaimDueScheduledPost(ctx context.Context, accountID, id uuid.UUID, now time.Time) (status string, claimed bool, err error)
}

// SchedulerWorker polls for due scheduled posts and publishes events
type SchedulerWorker struct {
	store     SchedulerStore
	publisher EventPublisher
	logger    *observability.Logger
	interval  time.Duration
}

// NewSchedulerWorker creates a new scheduler worker
func NewSchedulerWorker(schedulerStore SchedulerStore, publisher EventPublisher, logger *observability.Logger) *SchedulerWorker {
	return &SchedulerWorker{
		store:     schedulerStore,
		publisher: publisher,
		logger:    logger,
		interval:  30 * time.Second,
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

	sent := 0
	for _, post := range posts {
		postCtx := observability.WithFields(ctx,
			observability.Field{Key: "event_type", Value: "post.publish"},
			observability.Field{Key: "post_id", Value: post.ID.String()},
			observability.Field{Key: "account_id", Value: post.AccountID.String()},
		)

		status, claimed, err := w.store.ClaimDueScheduledPost(postCtx, post.AccountID, post.ID, now)
		if err != nil {
			w.logger.Error(postCtx, "failed to claim scheduled post", err)
			continue
		}
		if !claimed {
			w.logger.Info(postCtx, "scheduled post already claimed or not due")
			continue
		}
		if status != "publishing" {
			w.logger.Error(postCtx, "scheduled post has no platform posts", fmt.Errorf("claim set status %q", status))
			continue
		}

		event := PublishEvent{
			PostID:    post.ID,
			AccountID: post.AccountID,
		}
		if err := w.publisher.Publish(postCtx, "post.publish", post.ID.String(), event); err != nil {
			w.logger.Error(postCtx, fmt.Sprintf("failed to publish scheduled post %s", post.ID), err)
			continue
		}
		sent++
	}

	if sent > 0 {
		w.logger.Info(ctx, fmt.Sprintf("scheduled %d posts for publishing", sent))
	}

	return nil
}

func (w *SchedulerWorker) Name() string {
	return "scheduler-worker"
}
