package observability

import (
	"context"
	"fmt"
	"time"

	"github.com/getsentry/sentry-go"
)

var sentryCorrelationKeys = map[string]struct{}{
	KeyTraceID:        {},
	KeyAccountID:      {},
	KeyProjectID:      {},
	KeyRunID:          {},
	KeyTurnID:         {},
	KeyEventID:        {},
	KeyRuleInstanceID: {},
	KeyConnectionID:   {},
	KeyActionID:       {},
	"processor":       {},
	"consumer_group":  {},
	"topic":           {},
	"event_type":      {},
	"tick":            {},
}

// SentryReporter owns a private hub rather than the global one so tests and
// multiple instances never share state.
type SentryReporter struct {
	hub *sentry.Hub
}

func NewSentryReporter(dsn, environment string, beforeSend func(*sentry.Event, *sentry.EventHint) *sentry.Event) (*SentryReporter, error) {
	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:         dsn,
		Environment: environment,
		BeforeSend: func(e *sentry.Event, h *sentry.EventHint) *sentry.Event {
			e = ScrubEvent(e, h)
			if beforeSend == nil {
				return e
			}
			return beforeSend(e, h)
		},
		AttachStacktrace: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create sentry client: %w", err)
	}
	return &SentryReporter{hub: sentry.NewHub(client, sentry.NewScope())}, nil
}

// Report must not log through the Logger: the Logger forwards errors here.
func (r *SentryReporter) Report(ctx context.Context, msg string, err error) {
	if r == nil || r.hub == nil {
		return
	}

	// Only correlation keys are tagged so redacted fields never reach Sentry.
	tags := make(map[string]string)
	for _, f := range getObservabilityFields(ctx) {
		if _, ok := sentryCorrelationKeys[f.Key]; ok {
			tags[f.Key] = fmt.Sprint(f.Value)
		}
	}
	if traceID := TraceIDFromContext(ctx); traceID != "" {
		tags[KeyTraceID] = traceID
	}

	r.hub.WithScope(func(scope *sentry.Scope) {
		scope.SetTags(tags)
		if err != nil {
			r.hub.CaptureEvent(r.exceptionEvent(msg, err))
			return
		}
		r.hub.CaptureMessage(msg)
	})
}

func (r *SentryReporter) exceptionEvent(msg string, err error) *sentry.Event {
	event := sentry.NewEvent()
	event.Level = sentry.LevelError
	event.Message = msg
	event.Exception = []sentry.Exception{{
		Type:       fmt.Sprintf("%T", err),
		Value:      ErrorChain(err),
		Stacktrace: sentry.NewStacktrace(),
	}}
	return event
}

func (r *SentryReporter) Flush(timeout time.Duration) bool {
	if r == nil || r.hub == nil {
		return true
	}
	return r.hub.Flush(timeout)
}
