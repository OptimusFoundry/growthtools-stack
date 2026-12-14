package observability

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

type obsSyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *obsSyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *obsSyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type obsNested struct {
	Text string `json:"text"`
	Safe string `json:"safe"`
}

type obsPayload struct {
	Text    string            `json:"text"`
	Prompt  string            `json:"prompt"`
	Body    string            `json:"body"`
	Safe    string            `json:"safe"`
	Nested  obsNested         `json:"nested"`
	Items   []obsNested       `json:"items"`
	Headers map[string]string `json:"headers"`
}

func obsSamplePayload() obsPayload {
	return obsPayload{
		Text:   "top-text-value",
		Prompt: "top-prompt-value",
		Body:   "top-body-value",
		Safe:   "top-safe-value",
		Nested: obsNested{Text: "nested-text-value", Safe: "nested-safe-value"},
		Items:  []obsNested{{Text: "item-text-value", Safe: "item-safe-value"}},
		Headers: map[string]string{
			"Authorization": "bearer-header-value",
			"ACCESS_TOKEN":  "access-token-value",
			"X-Other":       "other-header-value",
		},
	}
}

var obsRedactedValues = []string{
	"top-text-value", "top-prompt-value", "top-body-value",
	"nested-text-value", "item-text-value",
	"bearer-header-value", "access-token-value",
}

var obsSafeValues = []string{
	"top-safe-value", "nested-safe-value", "item-safe-value", "other-header-value",
}

func TestLogger_Redaction(t *testing.T) {
	t.Parallel()

	samplePtr := func() *obsPayload { p := obsSamplePayload(); return &p }

	tests := []struct {
		name        string
		level       zapcore.Level
		fields      []Field
		log         func(l *Logger, ctx context.Context)
		wantAbsent  []string
		wantPresent []string
	}{
		{
			name:        "info drops redacted keys nested in a struct and keeps siblings",
			level:       zapcore.InfoLevel,
			fields:      []Field{{Key: "payload", Value: obsSamplePayload()}},
			log:         func(l *Logger, ctx context.Context) { l.Info(ctx, "msg") },
			wantAbsent:  obsRedactedValues,
			wantPresent: obsSafeValues,
		},
		{
			name:        "info drops redacted keys behind a pointer value",
			level:       zapcore.InfoLevel,
			fields:      []Field{{Key: "payload", Value: samplePtr()}},
			log:         func(l *Logger, ctx context.Context) { l.Info(ctx, "msg") },
			wantAbsent:  obsRedactedValues,
			wantPresent: obsSafeValues,
		},
		{
			name:        "debug keeps every value",
			level:       zapcore.DebugLevel,
			fields:      []Field{{Key: "payload", Value: obsSamplePayload()}},
			log:         func(l *Logger, ctx context.Context) { l.Debug(ctx, "msg") },
			wantPresent: append(append([]string{}, obsRedactedValues...), obsSafeValues...),
		},
		{
			name:  "info drops a top-level redacted field",
			level: zapcore.InfoLevel,
			fields: []Field{
				{Key: "token", Value: "top-level-token-value"},
				{Key: "Password", Value: "top-level-password-value"},
				{Key: "visible", Value: "top-level-visible-value"},
			},
			log:         func(l *Logger, ctx context.Context) { l.Info(ctx, "msg") },
			wantAbsent:  []string{"top-level-token-value", "top-level-password-value"},
			wantPresent: []string{"top-level-visible-value"},
		},
		{
			name:        "warn drops redacted keys",
			level:       zapcore.InfoLevel,
			fields:      []Field{{Key: "payload", Value: obsSamplePayload()}},
			log:         func(l *Logger, ctx context.Context) { l.Warn(ctx, "msg") },
			wantAbsent:  obsRedactedValues,
			wantPresent: obsSafeValues,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buf := &obsSyncBuffer{}
			l := NewLoggerTo(buf, tt.level)
			ctx := WithFields(context.Background(), tt.fields...)

			tt.log(l, ctx)

			out := buf.String()
			require.NotEmpty(t, out, "logger wrote nothing to the supplied writer")
			for _, v := range tt.wantAbsent {
				assert.NotContains(t, out, v)
			}
			for _, v := range tt.wantPresent {
				assert.Contains(t, out, v)
			}
		})
	}
}
