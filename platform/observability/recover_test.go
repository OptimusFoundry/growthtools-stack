package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

const recoverSentinel = "victim@example.com"

type recoverSpy struct {
	inner *SentryReporter
	mu    sync.Mutex
	errs  []error
	msgs  []string
}

func (s *recoverSpy) Report(ctx context.Context, msg string, err error) {
	s.mu.Lock()
	s.errs = append(s.errs, err)
	s.msgs = append(s.msgs, msg)
	s.mu.Unlock()
	if s.inner != nil {
		s.inner.Report(ctx, msg, err)
	}
}

func (s *recoverSpy) Flush(d time.Duration) bool {
	if s.inner == nil {
		return true
	}
	return s.inner.Flush(d)
}

func TestLogger_Recover(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		panicVal any
		wantType string
	}{
		{name: "string panic carrying an email", panicVal: "user typed " + recoverSentinel, wantType: "string"},
		{name: "error panic carrying an email", panicVal: errors.New("bad " + recoverSentinel), wantType: "*errors.errorString"},
		{name: "struct panic carrying an email", panicVal: struct{ Email string }{recoverSentinel}, wantType: "struct { Email string }"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			events := make(chan *sentry.Event, 4)
			sr, err := NewSentryReporter(sentryTestDSN, "test", func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
				events <- e
				return nil
			})
			require.NoError(t, err)
			spy := &recoverSpy{inner: sr}

			buf := &bytes.Buffer{}
			l := NewLoggerTo(buf, zapcore.DebugLevel)
			l.SetErrorReporter(spy)
			ctx := WithFields(context.Background(), Field{Key: KeyRunID, Value: "run-1"})

			require.NotPanics(t, func() {
				func() {
					defer l.Recover(ctx, "consumer worker")
					panic(tt.panicVal)
				}()
			})
			require.True(t, sr.Flush(2*time.Second))

			assert.NotContains(t, buf.String(), recoverSentinel)

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			require.Len(t, lines, 1)
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
			assert.Equal(t, "error", entry["level"])
			assert.Equal(t, "consumer worker panicked", entry["msg"])
			assert.Equal(t, "panic in consumer worker ("+tt.wantType+")", entry["error"])

			spy.mu.Lock()
			defer spy.mu.Unlock()
			require.Len(t, spy.errs, 1)
			require.Error(t, spy.errs[0])
			assert.NotContains(t, spy.errs[0].Error(), recoverSentinel)
			var pe PanicError
			require.ErrorAs(t, spy.errs[0], &pe)
			assert.Equal(t, "consumer worker", pe.Where)
			assert.Equal(t, tt.wantType, pe.Type)
			assert.Equal(t, "consumer worker panicked", spy.msgs[0])

			select {
			case e := <-events:
				assert.NotContains(t, sentryTestEventText(e), recoverSentinel)
				require.NotEmpty(t, e.Exception)
				assert.Contains(t, e.Exception[0].Value, "PanicError")
				assert.Equal(t, "run-1", e.Tags[KeyRunID])
			case <-time.After(time.Second):
				t.Fatal("no event captured for the recovered panic")
			}
		})
	}
}

func TestLogger_Recover_NoPanic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "logs nothing and reports nothing when the function returns normally"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			buf := &bytes.Buffer{}
			l := NewLoggerTo(buf, zapcore.DebugLevel)
			spy := &recoverSpy{}
			l.SetErrorReporter(spy)

			func() {
				defer l.Recover(context.Background(), "consumer worker")
			}()

			assert.Empty(t, buf.String())
			assert.Empty(t, spy.errs)
		})
	}
}

func TestPanicError_Error(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		pe   PanicError
		want string
	}{
		{name: "formats where and type without any panic text", pe: PanicError{Where: "http handler", Type: "string"}, want: "panic in http handler (string)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pe := tt.pe
			assert.Equal(t, tt.want, pe.Error())
		})
	}
}
