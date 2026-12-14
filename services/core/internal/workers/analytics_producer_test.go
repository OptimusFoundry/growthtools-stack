package workers

import (
	"context"
	"errors"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyticsProducerWorker_ProcessAnalytics(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	firstRow := store.RetryablePlatformPost{PlatformPost: store.PlatformPost{ID: uuid.New(), Platform: "x"}, AccountID: uuid.New()}
	secondRow := store.RetryablePlatformPost{PlatformPost: store.PlatformPost{ID: uuid.New(), Platform: "bluesky"}, AccountID: uuid.New()}
	errStoreDown := errors.New("db down")
	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name       string
		rows       []store.RetryablePlatformPost
		listErr    error
		failKey    string
		wantErr    error
		wantEvents []store.RetryablePlatformPost
		wantCalls  int
	}{
		{
			name:       "two rows send one analytics.collect event each",
			rows:       []store.RetryablePlatformPost{firstRow, secondRow},
			wantEvents: []store.RetryablePlatformPost{firstRow, secondRow},
			wantCalls:  2,
		},
		{
			name:       "insert failure for the first row still sends the second and returns no error",
			rows:       []store.RetryablePlatformPost{firstRow, secondRow},
			failKey:    firstRow.ID.String(),
			wantEvents: []store.RetryablePlatformPost{secondRow},
			wantCalls:  2,
		},
		{
			name:    "store error returns the wrapped error and sends nothing",
			listErr: errStoreDown,
			wantErr: errStoreDown,
		},
		{
			name: "no published rows send nothing",
			rows: make([]store.RetryablePlatformPost, 0),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			producerStore := &mockAnalyticsProducerStore{
				getPublishedPlatformPostsForAnalytics: func(context.Context, time.Time) ([]store.RetryablePlatformPost, error) {
					return tt.rows, tt.listErr
				},
			}
			writer := &mockOutboxWriter{
				insertFn: func(_ context.Context, events ...outbox.Event) error {
					for _, event := range events {
						if tt.failKey != "" && event.Key == tt.failKey {
							return errOutboxDown
						}
					}
					return nil
				},
			}
			worker := NewAnalyticsProducerWorker(producerStore, writer, logger)

			err := worker.processAnalytics(context.Background())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCalls, writer.insertCalls)
			require.Len(t, writer.events, len(tt.wantEvents))
			for i, row := range tt.wantEvents {
				event := writer.events[i]
				assert.Equal(t, topics.AnalyticsCollect, event.Topic)
				assert.Equal(t, "analytics.collect", event.Type)
				assert.Equal(t, row.ID.String(), event.Key)
				assert.Equal(t, row.AccountID, event.AccountID)
				data := payloadOf(t, event)
				assert.Equal(t, row.AccountID.String(), data["account_id"])
				assert.Equal(t, row.ID.String(), data["platform_post_id"])
				assert.Equal(t, row.Platform, data["platform"])
			}
		})
	}
}

// mockAnalyticsProducerStore implements AnalyticsProducerStore for testing
type mockAnalyticsProducerStore struct {
	getPublishedPlatformPostsForAnalytics func(ctx context.Context, cutoff time.Time) ([]store.RetryablePlatformPost, error)
}

func (m *mockAnalyticsProducerStore) GetPublishedPlatformPostsForAnalytics(ctx context.Context, cutoff time.Time) ([]store.RetryablePlatformPost, error) {
	if m.getPublishedPlatformPostsForAnalytics != nil {
		return m.getPublishedPlatformPostsForAnalytics(ctx, cutoff)
	}
	return make([]store.RetryablePlatformPost, 0), nil
}

var _ AnalyticsProducerStore = (*mockAnalyticsProducerStore)(nil)
