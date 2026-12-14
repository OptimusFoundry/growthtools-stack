package workers

import (
	"context"
	"testing"

	"meerkat/platform/observability"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartWorkSpan_KeepsExistingTrace(t *testing.T) {
	t.Parallel()

	const existingTraceID = "fedcba9876543210fedcba9876543210"

	tests := []struct {
		name    string
		traceID string
	}{
		{name: "a context with a trace ID keeps it and ends nothing", traceID: existingTraceID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tracedCtx, err := observability.ContextWithTraceID(context.Background(), tt.traceID)
			require.NoError(t, err)

			spanCtx, end := startWorkSpan(tracedCtx, "scheduler.publish")
			require.NotNil(t, end)
			end()

			assert.Equal(t, tt.traceID, observability.TraceIDFromContext(spanCtx))
		})
	}
}

func TestStartWorkSpan_StartsSpan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		spanName string
	}{
		{name: "a context with no trace gets a span with a trace ID", spanName: "recovery.sweep"},
		{name: "the span of the analytics tick has a trace ID", spanName: "analytics-producer.collect"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.Empty(t, observability.TraceIDFromContext(context.Background()))

			spanCtx, end := startWorkSpan(context.Background(), tt.spanName)
			require.NotNil(t, end)
			defer end()

			assert.NotEmpty(t, observability.TraceIDFromContext(spanCtx))
		})
	}
}
