//go:build integration

// These tests do not call t.Parallel: StartWorkers starts the runtime once for
// the process, so this package owns the broker topics while it runs.
package testenv_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartWorkers_sendsOutboxRow(t *testing.T) {
	tests := []struct {
		name      string
		topic     string
		eventType string
	}{
		{name: "publishes an analytics.collect row to the broker", topic: topics.AnalyticsCollect, eventType: "analytics.collect"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			user := testkit.SeedUserWithAccount(t, env.DB, env.JWTSecret())
			require.NoError(t, env.StartWorkers())

			traceID := strings.ReplaceAll(uuid.New().String(), "-", "")
			ctx, err := observability.ContextWithTraceID(context.Background(), traceID)
			require.NoError(t, err)
			rowKey := uuid.New().String()
			writer := outbox.NewWriter(env.DB, observability.NewLogger())
			require.NoError(t, writer.Insert(ctx, outbox.Event{
				AccountID: user.AccountID,
				Topic:     tt.topic,
				Type:      tt.eventType,
				Key:       rowKey,
				Payload:   map[string]any{"account_id": user.AccountID.String()},
			}))

			rows := env.OutboxRowsByKey(t, rowKey)
			require.Len(t, rows, 1)
			published := env.WaitPublished(t, rows[0].ID)

			assert.NotNil(t, published.PublishedAt)
			// Only a failed send counts an attempt, so a first-try send leaves it at 0.
			assert.Equal(t, 0, published.Attempts)
			assert.Equal(t, tt.topic, published.Topic)
		})
	}
}

func TestStartOutage_healthServesWithClosedBroker(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus int
	}{
		{name: "answers /health with 200 while the broker address is closed", wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			closedBrokerAddr := testkit.FreePort(t)
			require.NotEmpty(t, closedBrokerAddr)

			outage := env.StartOutage(t, closedBrokerAddr)
			require.NotEmpty(t, outage.BaseURL)

			httpClient := &http.Client{Timeout: 5 * time.Second}
			healthResponse, err := httpClient.Get(outage.BaseURL + "/health")
			require.NoError(t, err)
			defer healthResponse.Body.Close()

			assert.Equal(t, tt.wantStatus, healthResponse.StatusCode)
		})
	}
}
