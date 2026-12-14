package events

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

type Recorded struct {
	Name   string
	IDs    IDs
	Fields map[string]any
}

type Test struct {
	defs     []Def
	exporter *memoryExporter
}

type memoryExporter struct {
	mu     sync.Mutex
	bodies []string
}

func (m *memoryExporter) Export(_ context.Context, records []sdklog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range records {
		m.bodies = append(m.bodies, r.Body().AsString())
	}
	return nil
}

func (m *memoryExporter) Shutdown(context.Context) error   { return nil }
func (m *memoryExporter) ForceFlush(context.Context) error { return nil }

func NewTest(defs []Def) (*Emitter, *Test) {
	return newTestEmitter(true, defs)
}

// The simple processor exports inside Emit, so a test reads its events without flushing.
func newTestEmitter(strict bool, defs []Def) (*Emitter, *Test) {
	exporter := &memoryExporter{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter)))
	return newEmitter(provider.Logger(loggerScopeName), "test", strict), &Test{exporter: exporter, defs: defs}
}

func (t *Test) bodies() []string {
	t.exporter.mu.Lock()
	defer t.exporter.mu.Unlock()
	return append([]string(nil), t.exporter.bodies...)
}

func (t *Test) Events(tb testing.TB) []Recorded {
	tb.Helper()
	bodies := t.bodies()
	recorded := make([]Recorded, 0, len(bodies))
	for _, body := range bodies {
		dec := json.NewDecoder(bytes.NewReader([]byte(body)))
		dec.UseNumber()
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			tb.Fatalf("events: body is not JSON: %v: %s", err, body)
		}

		rec := Recorded{Fields: map[string]any{}}
		rec.Name, _ = line["event"].(string)
		rec.IDs = IDs{
			AccountID: lineID(tb, line, "account_id"),
			UserID:    lineID(tb, line, "user_id"),
			ProjectID: lineID(tb, line, "project_id"),
		}

		kinds := map[string]Kind{}
		known := false
		for _, d := range t.defs {
			if d.Name != rec.Name {
				continue
			}
			known = true
			for _, f := range d.Fields {
				kinds[f.Name] = f.Kind
			}
		}

		for k, v := range line {
			switch k {
			case "event", "ts", "service", "trace_id", "account_id", "user_id", "project_id":
				continue
			}
			if !known {
				rec.Fields[k] = plainValue(v)
				continue
			}
			kind, ok := kinds[k]
			if !ok {
				tb.Fatalf("events: %s has unknown field %q", rec.Name, k)
			}
			rec.Fields[k] = convertValue(tb, rec.Name, k, kind, v)
		}
		recorded = append(recorded, rec)
	}
	return recorded
}

func lineID(tb testing.TB, line map[string]any, key string) uuid.UUID {
	tb.Helper()
	raw, ok := line[key]
	if !ok {
		return uuid.Nil
	}
	s, _ := raw.(string)
	id, err := uuid.Parse(s)
	if err != nil {
		tb.Fatalf("events: %s %v is not a uuid: %v", key, raw, err)
	}
	return id
}

func plainValue(v any) any {
	if n, ok := v.(json.Number); ok {
		f, _ := n.Float64()
		return f
	}
	return v
}

func convertValue(tb testing.TB, event, name string, kind Kind, v any) any {
	tb.Helper()
	switch kind {
	case KindString:
		if s, ok := v.(string); ok {
			return s
		}
	case KindInt:
		if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil {
				return i
			}
		}
	case KindFloat:
		if n, ok := v.(json.Number); ok {
			if f, err := n.Float64(); err == nil {
				return f
			}
		}
	case KindBool:
		if b, ok := v.(bool); ok {
			return b
		}
	case KindID:
		if s, ok := v.(string); ok {
			if id, err := uuid.Parse(s); err == nil {
				return id
			}
		}
	}
	tb.Fatalf("events: %s field %q value %v does not convert to %s", event, name, v, kind)
	return nil
}
