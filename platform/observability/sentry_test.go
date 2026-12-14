package observability

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

const sentryTestDSN = "https://public@example.invalid/1"

func sentryTestNewReporter(t *testing.T) (*SentryReporter, chan *sentry.Event) {
	t.Helper()
	events := make(chan *sentry.Event, 4)
	r, err := NewSentryReporter(sentryTestDSN, "test", func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
		events <- e
		return nil
	})
	require.NoError(t, err)
	require.NotNil(t, r)
	return r, events
}

func sentryTestSpanContext(t *testing.T) (context.Context, string) {
	t.Helper()
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})
	require.True(t, sc.IsValid())
	return trace.ContextWithSpanContext(context.Background(), sc), sc.TraceID().String()
}

func sentryTestEventText(e *sentry.Event) string {
	s := fmt.Sprintf("%v|%v|%s", e.Tags, e.Contexts, e.Message)
	for _, ex := range e.Exception {
		s += "|" + ex.Value + "|" + ex.Type
	}
	return s
}

func TestSentryReporter_Report(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		fields []Field
		err    error
		msg    string
		check  func(t *testing.T, e *sentry.Event, traceID string)
	}{
		{
			name:   "tags trace_id and correlation keys from context",
			fields: []Field{{Key: KeyAccountID, Value: "acc-1"}, {Key: KeyRunID, Value: "run-1"}},
			err:    errors.New("boom"),
			msg:    "run failed",
			check: func(t *testing.T, e *sentry.Event, traceID string) {
				assert.Equal(t, traceID, e.Tags[KeyTraceID])
				assert.Equal(t, "acc-1", e.Tags[KeyAccountID])
				assert.Equal(t, "run-1", e.Tags[KeyRunID])
				require.NotEmpty(t, e.Exception)
				assert.Equal(t, "*errors.errorString", e.Exception[len(e.Exception)-1].Value)
			},
		},
		{
			name: "span trace_id wins over a trace_id context field",
			fields: []Field{
				{Key: KeyTraceID, Value: "from-field"},
				{Key: KeyAccountID, Value: "acc-1"},
			},
			err: errors.New("boom"),
			msg: "run failed",
			check: func(t *testing.T, e *sentry.Event, traceID string) {
				assert.Equal(t, traceID, e.Tags[KeyTraceID])
				assert.Equal(t, "acc-1", e.Tags[KeyAccountID])
			},
		},
		{
			name: "never attaches text body or prompt fields",
			fields: []Field{
				{Key: KeyAccountID, Value: "acc-1"},
				{Key: "text", Value: "secret-text-value"},
				{Key: "body", Value: "secret-body-value"},
				{Key: "prompt", Value: "secret-prompt-value"},
			},
			err: errors.New("boom"),
			msg: "run failed",
			check: func(t *testing.T, e *sentry.Event, _ string) {
				assert.Equal(t, "acc-1", e.Tags[KeyAccountID])
				for _, k := range []string{"text", "body", "prompt"} {
					assert.NotContains(t, e.Tags, k)
					assert.NotContains(t, e.Contexts, k)
				}
				all := sentryTestEventText(e)
				for _, v := range []string{"secret-text-value", "secret-body-value", "secret-prompt-value"} {
					assert.NotContains(t, all, v)
				}
			},
		},
		{
			name:   "nil error produces a message event",
			fields: []Field{{Key: KeyAccountID, Value: "acc-1"}},
			err:    nil,
			msg:    "something notable",
			check: func(t *testing.T, e *sentry.Event, traceID string) {
				assert.Equal(t, "something notable", e.Message)
				assert.Empty(t, e.Exception)
				assert.Equal(t, traceID, e.Tags[KeyTraceID])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, events := sentryTestNewReporter(t)
			ctx, traceID := sentryTestSpanContext(t)
			require.NotEmpty(t, traceID)
			assert.Equal(t, traceID, TraceIDFromContext(ctx))
			ctx = WithFields(ctx, tt.fields...)

			r.Report(ctx, tt.msg, tt.err)
			require.True(t, r.Flush(2*time.Second))

			select {
			case e := <-events:
				require.NotNil(t, e)
				if tt.err != nil {
					assert.Equal(t, tt.msg, e.Message)
				}
				tt.check(t, e, traceID)
			case <-time.After(time.Second):
				t.Fatal("no event captured by BeforeSend")
			}
		})
	}
}

func TestNewSentryReporter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		dsn     string
		wantErr bool
	}{
		{name: "returns reporter for a valid DSN", dsn: sentryTestDSN},
		{name: "returns error for an invalid DSN", dsn: "not a dsn://%%", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := NewSentryReporter(tt.dsn, "test", nil)
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, r)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, r)
		})
	}
}

func TestSentryReporter_NilReceiver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "Report does not panic and Flush returns true on a nil reporter"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r *SentryReporter
			assert.NotPanics(t, func() { r.Report(context.Background(), "msg", errors.New("boom")) })
			assert.True(t, r.Flush(time.Millisecond))
		})
	}
}

func TestSentryReporter_Report_Tags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		fields []Field
		want   map[string]string
	}{
		{
			name: "context carrying account, project, run and trace ids yields all four tags",
			fields: []Field{
				{Key: KeyAccountID, Value: "acc-1"},
				{Key: KeyProjectID, Value: "proj-1"},
				{Key: KeyRunID, Value: "run-1"},
			},
			want: map[string]string{KeyAccountID: "acc-1", KeyProjectID: "proj-1", KeyRunID: "run-1"},
		},
		{
			name: "consumer and tick identifiers are tagged",
			fields: []Field{
				{Key: "processor", Value: "rules"},
				{Key: "consumer_group", Value: "g1"},
				{Key: "topic", Value: "events"},
				{Key: "event_type", Value: "run.finished"},
				{Key: "tick", Value: "timers"},
			},
			want: map[string]string{"processor": "rules", "consumer_group": "g1", "topic": "events", "event_type": "run.finished", "tick": "timers"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, events := sentryTestNewReporter(t)
			ctx, traceID := sentryTestSpanContext(t)
			ctx = WithFields(ctx, tt.fields...)

			r.Report(ctx, "failed", errors.New("boom"))
			require.True(t, r.Flush(2*time.Second))

			select {
			case e := <-events:
				assert.Equal(t, traceID, e.Tags[KeyTraceID])
				for k, v := range tt.want {
					assert.Equal(t, v, e.Tags[k], k)
				}
			case <-time.After(time.Second):
				t.Fatal("no event captured by BeforeSend")
			}
		})
	}
}

func TestSentryReporter_Report_Scrubbed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		err       error
		wantValue string
	}{
		{
			name:      "exception value is the error chain and carries no message text",
			err:       fmt.Errorf("lookup %s: %w", scrubSentinel, errors.New("secret "+scrubSentinel)),
			wantValue: "*fmt.wrapError > *errors.errorString",
		},
		{
			name:      "single error reduces to its type",
			err:       errors.New("secret " + scrubSentinel),
			wantValue: "*errors.errorString",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, events := sentryTestNewReporter(t)
			ctx, _ := sentryTestSpanContext(t)

			r.Report(ctx, "run failed", tt.err)
			require.True(t, r.Flush(2*time.Second))

			select {
			case e := <-events:
				require.NotEmpty(t, e.Exception)
				assert.Equal(t, tt.wantValue, e.Exception[0].Value)
				assert.Equal(t, ErrorChain(tt.err), e.Exception[0].Value)
				assert.NotContains(t, sentryTestEventText(e), scrubSentinel)
				assert.NotNil(t, e.Exception[0].Stacktrace)
			case <-time.After(time.Second):
				t.Fatal("no event captured by BeforeSend")
			}
		})
	}
}
