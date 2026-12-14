package workers

import (
	"context"
	"errors"
	"fmt"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/platform/adapters"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// AnalyticsCollectEvent represents an analytics.collect Kafka event
type AnalyticsCollectEvent struct {
	AccountID      uuid.UUID `json:"account_id"`
	PlatformPostID uuid.UUID `json:"platform_post_id"`
	Platform       string    `json:"platform"`
}

// Validate refuses a nil account_id, a nil platform_post_id and an empty platform.
func (e AnalyticsCollectEvent) Validate() error {
	if e.AccountID == uuid.Nil {
		return errors.New("account_id is nil")
	}
	if e.PlatformPostID == uuid.Nil {
		return errors.New("platform_post_id is nil")
	}
	if e.Platform == "" {
		return errors.New("platform is empty")
	}
	return nil
}

// AnalyticsStore defines store operations needed by the analytics worker
type AnalyticsStore interface {
	GetPlatformPostByID(ctx context.Context, id uuid.UUID) (store.PlatformPost, error)
	GetPlatformPostOwner(ctx context.Context, platformPostID uuid.UUID) (store.PlatformPostOwner, error)
	ListPlatformConnectionsByAccount(ctx context.Context, accountID uuid.UUID) ([]store.PlatformConnection, error)
	RecordPostAnalytics(ctx context.Context, params store.RecordPostAnalyticsParams) (store.PostAnalytics, error)
	MarkPlatformPostAnalyticsUnavailable(ctx context.Context, id uuid.UUID) error
}

// AnalyticsWorker processes analytics.collect events and pulls metrics from platforms
type AnalyticsWorker struct {
	store          AnalyticsStore
	registry       *adapters.AdapterRegistry
	tokenRefresher TokenRefresher
	logger         *observability.Logger
}

// NewAnalyticsWorker creates a new analytics collection worker
func NewAnalyticsWorker(analyticsStore AnalyticsStore, registry *adapters.AdapterRegistry, tokenRefresher TokenRefresher, logger *observability.Logger) *AnalyticsWorker {
	return &AnalyticsWorker{
		store:          analyticsStore,
		registry:       registry,
		tokenRefresher: tokenRefresher,
		logger:         logger,
	}
}

// Process handles one analytics.collect envelope.
func (w *AnalyticsWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	event, err := consume.DecodeData[AnalyticsCollectEvent](msg)
	if err != nil {
		return err
	}

	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "analytics.collect"},
		observability.Field{Key: "platform_post_id", Value: event.PlatformPostID.String()},
		observability.Field{Key: "account_id", Value: event.AccountID.String()},
		observability.Field{Key: "platform", Value: event.Platform},
	)

	w.logger.Info(ctx, fmt.Sprintf("collecting analytics for platform post %s on %s", event.PlatformPostID, event.Platform))

	row, err := w.store.GetPlatformPostOwner(ctx, event.PlatformPostID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: platform post has no live owner row: %w", consume.ErrMalformed, err)
		}
		return fmt.Errorf("get platform post owner: %w", err)
	}
	if row.AccountID != event.AccountID || row.Platform != event.Platform {
		return fmt.Errorf("%w: event owner differs from the platform post row", consume.ErrMalformed)
	}
	event.AccountID = row.AccountID
	event.Platform = row.Platform

	pp, err := w.store.GetPlatformPostByID(ctx, event.PlatformPostID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("platform post not found: %w: %w", consume.ErrAlreadyDone, err)
		}
		return fmt.Errorf("get platform post for analytics: %w", err)
	}

	if pp.PlatformPostID == nil || *pp.PlatformPostID == "" {
		w.logger.Info(ctx, "platform post has no external ID, skipping analytics")
		return nil
	}

	connections, err := w.store.ListPlatformConnectionsByAccount(ctx, event.AccountID)
	if err != nil {
		return fmt.Errorf("list connections for analytics: %w", err)
	}

	var conn store.PlatformConnection
	found := false
	for _, c := range connections {
		if c.Platform == event.Platform {
			conn = c
			found = true
			break
		}
	}
	if !found {
		w.logger.Info(ctx, fmt.Sprintf("no connection found for platform %s, skipping analytics", event.Platform))
		return nil
	}

	if w.tokenRefresher != nil {
		refreshed, refreshErr := w.tokenRefresher.EnsureFreshConnection(ctx, conn)
		if refreshErr != nil {
			w.logger.Error(ctx, fmt.Sprintf("failed to refresh token for %s, skipping analytics", event.Platform), refreshErr)
			return nil
		}
		conn = refreshed
	}

	adapter, err := w.registry.Get(event.Platform)
	if err != nil {
		w.logger.Error(ctx, fmt.Sprintf("adapter not found for platform %s, skipping analytics", event.Platform), err)
		return nil
	}

	engagement, err := adapter.GetEngagement(ctx, *pp.PlatformPostID, conn)
	if err != nil {
		if errors.Is(err, adapters.ErrPostNotFound) {
			w.logger.Info(ctx, fmt.Sprintf("platform post not found on %s; marking analytics unavailable", event.Platform))
			if markErr := w.store.MarkPlatformPostAnalyticsUnavailable(ctx, event.PlatformPostID); markErr != nil {
				w.logger.Error(ctx, "failed to mark analytics unavailable", markErr)
			}
			return nil
		}
		w.logger.Error(ctx, "failed to get engagement for analytics", err)
		return nil
	}

	_, err = w.store.RecordPostAnalytics(ctx, store.RecordPostAnalyticsParams{
		PlatformPostID: event.PlatformPostID,
		Platform:       event.Platform,
		Impressions:    engagement.Impressions,
		Likes:          engagement.Likes,
		Comments:       engagement.Comments,
		Shares:         engagement.Shares,
		Clicks:         engagement.Clicks,
	})
	if err != nil {
		return fmt.Errorf("record analytics: %w", err)
	}

	w.logger.Info(ctx, fmt.Sprintf("recorded analytics for %s: impressions=%d, likes=%d", event.Platform, engagement.Impressions, engagement.Likes))
	return nil
}

func (w *AnalyticsWorker) Name() string {
	return "analytics-worker"
}
