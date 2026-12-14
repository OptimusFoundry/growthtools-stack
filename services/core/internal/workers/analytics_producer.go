package workers

import (
	"context"
	"fmt"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
)

// AnalyticsProducerStore defines the store operations needed by the analytics producer worker.
type AnalyticsProducerStore interface {
	GetPublishedPlatformPostsForAnalytics(ctx context.Context, cutoff time.Time) ([]store.RetryablePlatformPost, error)
}

// AnalyticsProducerWorker periodically finds published platform posts and writes an
// analytics.collect event for each one to the outbox, for the AnalyticsWorker to consume.
type AnalyticsProducerWorker struct {
	store    AnalyticsProducerStore
	writer   OutboxWriter
	logger   *observability.Logger
	interval time.Duration
}

// NewAnalyticsProducerWorker creates a new analytics producer worker.
func NewAnalyticsProducerWorker(s AnalyticsProducerStore, writer OutboxWriter, logger *observability.Logger) *AnalyticsProducerWorker {
	return &AnalyticsProducerWorker{
		store:    s,
		writer:   writer,
		logger:   logger,
		interval: 1 * time.Hour,
	}
}

func (w *AnalyticsProducerWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.processAnalytics(ctx); err != nil {
				w.logger.Error(ctx, "failed to process analytics collection", err)
			}
		}
	}
}

func (w *AnalyticsProducerWorker) processAnalytics(ctx context.Context) error {
	ctx, endSpan := startWorkSpan(ctx, "analytics-producer.collect")
	defer endSpan()

	cutoff := time.Now().UTC().Add(-7 * 24 * time.Hour)

	posts, err := w.store.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)
	if err != nil {
		return fmt.Errorf("failed to get published platform posts for analytics: %w", err)
	}

	queued := 0
	for _, pp := range posts {
		postCtx := observability.WithFields(ctx,
			observability.Field{Key: "event_type", Value: "analytics.collect"},
			observability.Field{Key: "platform_post_id", Value: pp.ID.String()},
			observability.Field{Key: "account_id", Value: pp.AccountID.String()},
		)
		err := w.writer.Insert(postCtx, outbox.Event{
			AccountID: pp.AccountID,
			Topic:     topics.AnalyticsCollect,
			Type:      "analytics.collect",
			Key:       pp.ID.String(),
			Payload: AnalyticsCollectEvent{
				AccountID:      pp.AccountID,
				PlatformPostID: pp.ID,
				Platform:       pp.Platform,
			},
		})
		if err != nil {
			w.logger.Error(postCtx, fmt.Sprintf("failed to write analytics.collect for platform post %s", pp.ID), err)
			continue
		}
		queued++
	}

	if queued > 0 {
		w.logger.Info(ctx, fmt.Sprintf("queued %d platform posts for analytics collection", queued))
	}
	return nil
}

func (w *AnalyticsProducerWorker) Name() string {
	return "analytics-producer-worker"
}
