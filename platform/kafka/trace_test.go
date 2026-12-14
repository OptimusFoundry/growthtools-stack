package kafka

import (
	"context"
	"errors"
	"testing"

	"meerkat/platform/observability"

	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func headerValues(headers []kafka.Header, key string) []string {
	values := make([]string, 0)
	for _, h := range headers {
		if h.Key == key {
			values = append(values, string(h.Value))
		}
	}
	return values
}

func baseHeaders() []kafka.Header {
	return []kafka.Header{
		{Key: "event_type", Value: []byte("user.created")},
		{Key: "account_id", Value: []byte("acct-1")},
	}
}

func TestInjectTrace(t *testing.T) {
	t.Parallel()

	stale := append(baseHeaders(),
		kafka.Header{Key: HeaderTraceparent, Value: []byte("00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")},
		kafka.Header{Key: HeaderTraceID, Value: []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")},
	)

	tests := []struct {
		name     string
		withSpan bool
		input    []kafka.Header
		check    func(t *testing.T, traceID string, got []kafka.Header)
	}{
		{
			name:     "adds traceparent and trace_id matching the span when ctx has a span",
			withSpan: true,
			input:    baseHeaders(),
			check: func(t *testing.T, traceID string, got []kafka.Header) {
				require.Len(t, traceID, 32)
				require.Len(t, headerValues(got, HeaderTraceparent), 1)
				assert.Contains(t, headerValues(got, HeaderTraceparent)[0], traceID)
				assert.Equal(t, []string{traceID}, headerValues(got, HeaderTraceID))
			},
		},
		{
			name:     "preserves existing event_type and account_id headers",
			withSpan: true,
			input:    baseHeaders(),
			check: func(t *testing.T, _ string, got []kafka.Header) {
				assert.Equal(t, []string{"user.created"}, headerValues(got, "event_type"))
				assert.Equal(t, []string{"acct-1"}, headerValues(got, "account_id"))
			},
		},
		{
			name:     "replaces a stale traceparent instead of duplicating it",
			withSpan: true,
			input:    stale,
			check: func(t *testing.T, traceID string, got []kafka.Header) {
				require.Len(t, traceID, 32)
				require.Len(t, headerValues(got, HeaderTraceparent), 1)
				assert.Contains(t, headerValues(got, HeaderTraceparent)[0], traceID)
				assert.Equal(t, []string{traceID}, headerValues(got, HeaderTraceID))
			},
		},
		{
			name:     "returns input headers unchanged when ctx has no span",
			withSpan: false,
			input:    baseHeaders(),
			check: func(t *testing.T, _ string, got []kafka.Header) {
				assert.Equal(t, baseHeaders(), got)
				assert.Empty(t, headerValues(got, HeaderTraceparent))
				assert.Empty(t, headerValues(got, HeaderTraceID))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			if tt.withSpan {
				var span trace.Span
				ctx, span = observability.StartSpan(ctx, "producer")
				defer span.End()
			}

			tt.check(t, observability.TraceIDFromContext(ctx), InjectTrace(ctx, tt.input))
		})
	}
}

func TestExtractTrace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		build func(t *testing.T) (producerCtx context.Context, headers []kafka.Header)
		check func(t *testing.T, producerCtx, got context.Context)
	}{
		{
			name: "round trip yields the producer trace id as a remote span",
			build: func(t *testing.T) (context.Context, []kafka.Header) {
				ctx, span := observability.StartSpan(context.Background(), "producer")
				t.Cleanup(func() { span.End() })
				return ctx, InjectTrace(ctx, nil)
			},
			check: func(t *testing.T, producerCtx, got context.Context) {
				want := observability.TraceIDFromContext(producerCtx)
				require.Len(t, want, 32)
				assert.Equal(t, want, observability.TraceIDFromContext(got))
				assert.True(t, trace.SpanContextFromContext(got).IsRemote())
			},
		},
		{
			name: "garbage traceparent returns ctx without a remote span",
			build: func(t *testing.T) (context.Context, []kafka.Header) {
				return context.Background(), []kafka.Header{
					{Key: HeaderTraceparent, Value: []byte("not-a-traceparent")},
				}
			},
			check: func(t *testing.T, _, got context.Context) {
				sc := trace.SpanContextFromContext(got)
				assert.False(t, sc.IsValid())
				assert.False(t, sc.IsRemote())
			},
		},
		{
			name: "no trace headers returns ctx without a remote span",
			build: func(t *testing.T) (context.Context, []kafka.Header) {
				return context.Background(), baseHeaders()
			},
			check: func(t *testing.T, _, got context.Context) {
				assert.False(t, trace.SpanContextFromContext(got).IsValid())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			producerCtx, headers := tt.build(t)
			tt.check(t, producerCtx, ExtractTrace(context.Background(), headers))
		})
	}
}

func TestStartConsumeSpan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		endErr error
	}{
		{name: "carries producer trace id with a new span id and end is safe with nil error", endErr: nil},
		{name: "carries producer trace id with a new span id and end is safe with non-nil error", endErr: errors.New("process failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			producerCtx, producerSpan := observability.StartSpan(context.Background(), "producer")
			defer producerSpan.End()
			msg := kafka.Message{Topic: "events", Headers: InjectTrace(producerCtx, nil)}

			ctx, end := StartConsumeSpan(context.Background(), msg)
			require.NotNil(t, end)

			producerTraceID := observability.TraceIDFromContext(producerCtx)
			require.Len(t, producerTraceID, 32)
			assert.Equal(t, producerTraceID, observability.TraceIDFromContext(ctx))
			consumeSC := trace.SpanContextFromContext(ctx)
			assert.True(t, consumeSC.SpanID().IsValid())
			assert.NotEqual(t, producerSpan.SpanContext().SpanID(), consumeSC.SpanID())

			assert.NotPanics(t, func() { end(tt.endErr) })
		})
	}
}
