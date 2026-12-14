package observability

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const scrubSentinel = "alice@example.com"

type scrubStatusErr struct{ status int }

func (e scrubStatusErr) Error() string   { return "upstream said " + scrubSentinel }
func (e scrubStatusErr) StatusCode() int { return e.status }

type scrubSQLStateErr struct{ state string }

func (e scrubSQLStateErr) Error() string    { return "db said " + scrubSentinel }
func (e scrubSQLStateErr) SQLState() string { return e.state }

func scrubDirtyEvent() *sentry.Event {
	return &sentry.Event{
		Level:       sentry.LevelError,
		Environment: "test",
		Message:     "run failed",
		Tags:        map[string]string{"account_id": "acc-1", "run_id": "run-1"},
		Fingerprint: []string{"run-failed"},
		Exception: []sentry.Exception{{
			Type:       "*errors.errorString",
			Value:      "boom " + scrubSentinel,
			Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{Function: "main.run"}}},
		}},
		Request:     &sentry.Request{Data: "body " + scrubSentinel, URL: "https://x.invalid/?q=" + scrubSentinel},
		User:        sentry.User{Email: scrubSentinel, ID: "u-1"},
		Modules:     map[string]string{"mod": "v1"},
		Breadcrumbs: []*sentry.Breadcrumb{{Message: "typed " + scrubSentinel, Data: map[string]interface{}{"k": scrubSentinel}}},
		Contexts: map[string]sentry.Context{
			"os":      {"name": "darwin"},
			"runtime": {"name": "go"},
			"custom":  {"text": scrubSentinel},
			"device":  {"model": scrubSentinel},
		},
	}
}

func TestScrubEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		event func() *sentry.Event
		hint  *sentry.EventHint
		check func(t *testing.T, got *sentry.Event)
	}{
		{
			name:  "drops exception text and keeps the type when no hint carries the error",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				require.Len(t, got.Exception, 1)
				assert.Equal(t, "*errors.errorString", got.Exception[0].Type)
				assert.Equal(t, "*errors.errorString", got.Exception[0].Value)
				assert.NotContains(t, got.Exception[0].Value, scrubSentinel)
			},
		},
		{
			name:  "uses the error chain of the hint original exception",
			event: scrubDirtyEvent,
			hint:  &sentry.EventHint{OriginalException: fmt.Errorf("wrap %s: %w", scrubSentinel, errors.New("inner"))},
			check: func(t *testing.T, got *sentry.Event) {
				require.Len(t, got.Exception, 1)
				assert.Equal(t, "*fmt.wrapError > *errors.errorString", got.Exception[0].Value)
			},
		},
		{
			name: "leaves an exception value that already equals the error chain form",
			event: func() *sentry.Event {
				e := scrubDirtyEvent()
				e.Exception[0].Type = "*fmt.wrapError"
				e.Exception[0].Value = "*fmt.wrapError > *errors.errorString"
				return e
			},
			check: func(t *testing.T, got *sentry.Event) {
				require.Len(t, got.Exception, 1)
				assert.Equal(t, "*fmt.wrapError > *errors.errorString", got.Exception[0].Value)
			},
		},
		{
			name:  "clears request, user, modules and breadcrumbs",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				assert.Nil(t, got.Request)
				assert.Equal(t, sentry.User{}, got.User)
				assert.Empty(t, got.Modules)
				assert.Empty(t, got.Breadcrumbs)
			},
		},
		{
			name:  "keeps only the os and runtime contexts",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				assert.Len(t, got.Contexts, 2)
				assert.Contains(t, got.Contexts, "os")
				assert.Contains(t, got.Contexts, "runtime")
				assert.NotContains(t, got.Contexts, "custom")
				assert.NotContains(t, got.Contexts, "device")
			},
		},
		{
			name:  "keeps tags, fingerprint, level, environment and stack trace",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				assert.Equal(t, map[string]string{"account_id": "acc-1", "run_id": "run-1"}, got.Tags)
				assert.Equal(t, []string{"run-failed"}, got.Fingerprint)
				assert.Equal(t, sentry.LevelError, got.Level)
				assert.Equal(t, "test", got.Environment)
				require.Len(t, got.Exception, 1)
				require.NotNil(t, got.Exception[0].Stacktrace)
				assert.Equal(t, "main.run", got.Exception[0].Stacktrace.Frames[0].Function)
			},
		},
		{
			name:  "keeps a short message",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				assert.Equal(t, "run failed", got.Message)
			},
		},
		{
			name: "truncates a message over 200 runes to 200",
			event: func() *sentry.Event {
				e := scrubDirtyEvent()
				e.Message = strings.Repeat("é", 250)
				return e
			},
			check: func(t *testing.T, got *sentry.Event) {
				assert.Equal(t, strings.Repeat("é", 200), got.Message)
			},
		},
		{
			name: "keeps a message of exactly 200 runes",
			event: func() *sentry.Event {
				e := scrubDirtyEvent()
				e.Message = strings.Repeat("é", 200)
				return e
			},
			check: func(t *testing.T, got *sentry.Event) {
				assert.Equal(t, strings.Repeat("é", 200), got.Message)
			},
		},
		{
			name:  "leaves no sentinel text anywhere in the event",
			event: scrubDirtyEvent,
			check: func(t *testing.T, got *sentry.Event) {
				assert.NotContains(t, fmt.Sprintf("%+v", *got), scrubSentinel)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ScrubEvent(tt.event(), tt.hint)
			require.NotNil(t, got)
			tt.check(t, got)
		})
	}
}

func TestErrorChain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		err          error
		want         string
		wantContains []string
	}{
		{name: "single error is its type", err: errors.New("boom " + scrubSentinel), want: "*errors.errorString"},
		{
			name: "wrapped error joins each unwrap level with a greater-than",
			err:  fmt.Errorf("ctx %s: %w", scrubSentinel, errors.New("inner")),
			want: "*fmt.wrapError > *errors.errorString",
		},
		{
			name: "three levels keep order outermost first",
			err:  fmt.Errorf("a: %w", fmt.Errorf("b: %w", errors.New("c"))),
			want: "*fmt.wrapError > *fmt.wrapError > *errors.errorString",
		},
		{
			name:         "postgres error adds its SQLSTATE in parentheses",
			err:          fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", Message: "duplicate " + scrubSentinel}),
			wantContains: []string{"*fmt.wrapError > ", "*pgconn.PgError", "(23505)"},
		},
		{
			name:         "error exposing an http status adds it in parentheses",
			err:          fmt.Errorf("call: %w", scrubStatusErr{status: 502}),
			wantContains: []string{"*fmt.wrapError > ", "observability.scrubStatusErr", "(502)"},
		},
		{
			name:         "any error exposing a SQL state shows its code in parentheses",
			err:          fmt.Errorf("insert: %w", scrubSQLStateErr{state: "40001"}),
			wantContains: []string{"*fmt.wrapError > ", "observability.scrubSQLStateErr", "(40001)"},
		},
		{name: "nil error is empty", err: nil, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ErrorChain(tt.err)
			assert.NotContains(t, got, scrubSentinel)
			if tt.wantContains == nil {
				assert.Equal(t, tt.want, got)
				return
			}
			for _, s := range tt.wantContains {
				assert.Contains(t, got, s)
			}
		})
	}
}
