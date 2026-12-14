// Package events emits product events: one JSON object per OTLP log record body,
// written unchanged by the collector to the product-events log group.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

const (
	tsLayout        = "2006-01-02T15:04:05.000000000Z07:00"
	maxStringRunes  = 64
	loggerScopeName = "meerkat/platform/observability/events"
)

type Warner interface {
	Warn(ctx context.Context, msg string)
}

type IDs struct {
	AccountID, UserID, ProjectID uuid.UUID
}

type Value struct {
	name string
	kind Kind
	s    string
	i    int64
	f    float64
	b    bool
	id   uuid.UUID
}

func String(name, v string) Value        { return Value{name: name, kind: KindString, s: v} }
func Int(name string, v int64) Value     { return Value{name: name, kind: KindInt, i: v} }
func Float(name string, v float64) Value { return Value{name: name, kind: KindFloat, f: v} }
func Bool(name string, v bool) Value     { return Value{name: name, kind: KindBool, b: v} }
func ID(name string, v uuid.UUID) Value  { return Value{name: name, kind: KindID, id: v} }

type Emitter struct {
	logger  otellog.Logger
	service string
	strict  bool

	mu     sync.Mutex
	warned map[string]struct{}
	warn   Warner
}

func newEmitter(logger otellog.Logger, service string, strict bool) *Emitter {
	return &Emitter{logger: logger, service: service, strict: strict, warned: map[string]struct{}{}}
}

func (e *Emitter) SetLogger(w Warner) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.warn = w
	e.mu.Unlock()
}

// Emit never blocks on export and never returns an error: a bad event is dropped through violation.
func (e *Emitter) Emit(ctx context.Context, d Def, ids IDs, vs ...Value) {
	if e == nil || e.logger == nil {
		return
	}
	if reason := check(d, ids, vs); reason != "" {
		e.violation(d, reason)
		return
	}

	now := time.Now().UTC()
	line := map[string]any{
		"event":      d.Name,
		"ts":         now.Format(tsLayout),
		"service":    e.service,
		"account_id": ids.AccountID.String(),
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		line["trace_id"] = sc.TraceID().String()
	}
	if ids.UserID != uuid.Nil {
		line["user_id"] = ids.UserID.String()
	}
	if ids.ProjectID != uuid.Nil {
		line["project_id"] = ids.ProjectID.String()
	}
	for _, v := range vs {
		switch v.kind {
		case KindString:
			line[v.name] = cutRunes(v.s, maxStringRunes)
		case KindInt:
			line[v.name] = v.i
		case KindFloat:
			line[v.name] = v.f
		case KindBool:
			line[v.name] = v.b
		case KindID:
			if v.id != uuid.Nil {
				line[v.name] = v.id.String()
			}
		}
	}

	body, err := json.Marshal(line)
	if err != nil {
		e.violation(d, "encode: "+err.Error())
		return
	}

	var rec otellog.Record
	rec.SetTimestamp(now)
	rec.SetObservedTimestamp(now)
	rec.SetSeverity(otellog.SeverityInfo)
	rec.SetBody(attribute.StringValue(string(body)))
	e.logger.Emit(ctx, rec)
}

func check(d Def, ids IDs, vs []Value) string {
	if ids.AccountID == uuid.Nil {
		return "account_id is nil"
	}
	if ids.UserID != uuid.Nil && !slices.Contains(d.IDs, "user_id") {
		return "user_id is not an id of this event"
	}
	if ids.ProjectID != uuid.Nil && !slices.Contains(d.IDs, "project_id") {
		return "project_id is not an id of this event"
	}
	seen := map[string]struct{}{}
	for _, v := range vs {
		idx := slices.IndexFunc(d.Fields, func(f Field) bool { return f.Name == v.name })
		if idx < 0 {
			return fmt.Sprintf("field %q is not a field of this event", v.name)
		}
		if want := d.Fields[idx].Kind; v.kind != want {
			return fmt.Sprintf("field %q is %s, want %s", v.name, v.kind, want)
		}
		if _, dup := seen[v.name]; dup {
			return fmt.Sprintf("field %q is given twice", v.name)
		}
		seen[v.name] = struct{}{}
		if v.kind == KindFloat && (math.IsNaN(v.f) || math.IsInf(v.f, 0)) {
			return fmt.Sprintf("field %q is not a finite number", v.name)
		}
	}
	return ""
}

func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// violation panics on a strict emitter so tests fail at the call site; in production it warns once per event name.
func (e *Emitter) violation(d Def, reason string) {
	msg := fmt.Sprintf("events: dropped %s: %s", d.Name, reason)
	if e.strict {
		panic(msg)
	}
	e.mu.Lock()
	_, seen := e.warned[d.Name]
	e.warned[d.Name] = struct{}{}
	w := e.warn
	e.mu.Unlock()
	if !seen && w != nil {
		w.Warn(context.Background(), msg)
	}
}
