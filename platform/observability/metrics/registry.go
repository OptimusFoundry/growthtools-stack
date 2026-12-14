// Package metrics defines the allowlisted OpenTelemetry metric catalogue and the registry that emits it.
package metrics

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var histogramBuckets = []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800}

type Sample struct {
	Value  float64
	Labels []Label
}

// Warner is satisfied by *observability.Logger; declared here so this package imports no feature code.
type Warner interface {
	Warn(ctx context.Context, msg string)
}

type gaugeState struct {
	mu      sync.RWMutex
	samples []gaugeSample
}

type gaugeSample struct {
	value float64
	attrs attribute.Set
}

// Registry is nil-receiver safe so unit tests can leave an emitter's Metrics dependency nil.
type Registry struct {
	meter  metric.Meter
	strict bool

	mu       sync.Mutex
	counters map[string]metric.Int64Counter
	floats   map[string]metric.Float64Counter
	hists    map[string]metric.Float64Histogram
	gauges   map[string]*gaugeState
	warned   map[string]struct{}
	logger   Warner
}

func newRegistry(meter metric.Meter, strict bool) *Registry {
	return &Registry{
		meter:    meter,
		strict:   strict,
		counters: map[string]metric.Int64Counter{},
		floats:   map[string]metric.Float64Counter{},
		hists:    map[string]metric.Float64Histogram{},
		gauges:   map[string]*gaugeState{},
		warned:   map[string]struct{}{},
	}
}

func (r *Registry) SetLogger(l Warner) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.logger = l
	r.mu.Unlock()
}

func (r *Registry) Add(d Def, n int64, ls ...Label) {
	if r == nil {
		return
	}
	attrs, ok := r.prepare(d, Counter, "Add", ls)
	if !ok {
		return
	}
	c, err := r.int64Counter(d)
	if err != nil {
		r.violation(d, "create instrument: "+err.Error())
		return
	}
	c.Add(context.Background(), n, metric.WithAttributeSet(attrs))
}

func (r *Registry) AddFloat(d Def, v float64, ls ...Label) {
	if r == nil {
		return
	}
	attrs, ok := r.prepare(d, FloatCounter, "AddFloat", ls)
	if !ok {
		return
	}
	c, err := r.float64Counter(d)
	if err != nil {
		r.violation(d, "create instrument: "+err.Error())
		return
	}
	c.Add(context.Background(), v, metric.WithAttributeSet(attrs))
}

func (r *Registry) Record(d Def, v float64, ls ...Label) {
	if r == nil {
		return
	}
	attrs, ok := r.prepare(d, Histogram, "Record", ls)
	if !ok {
		return
	}
	h, err := r.histogram(d)
	if err != nil {
		r.violation(d, "create instrument: "+err.Error())
		return
	}
	h.Record(context.Background(), v, metric.WithAttributeSet(attrs))
}

// ReplaceGauge swaps the whole series set, so a series absent from the latest call stops being exported.
func (r *Registry) ReplaceGauge(d Def, samples []Sample) {
	if r == nil {
		return
	}
	if d.Kind != Gauge {
		r.violation(d, "ReplaceGauge on a non-gauge def")
		return
	}
	next := make([]gaugeSample, 0, len(samples))
	for _, s := range samples {
		attrs, ok := r.attributes(d, s.Labels)
		if !ok {
			continue
		}
		next = append(next, gaugeSample{value: s.Value, attrs: attrs})
	}
	state, err := r.gauge(d)
	if err != nil {
		r.violation(d, "create instrument: "+err.Error())
		return
	}
	state.mu.Lock()
	state.samples = next
	state.mu.Unlock()
}

func (r *Registry) prepare(d Def, want Kind, method string, ls []Label) (attribute.Set, bool) {
	if d.Kind != want {
		r.violation(d, method+" on a def of a different kind")
		return attribute.Set{}, false
	}
	return r.attributes(d, ls)
}

func (r *Registry) attributes(d Def, ls []Label) (attribute.Set, bool) {
	kvs := make([]attribute.KeyValue, 0, len(ls))
	for _, l := range ls {
		if l.val == "" {
			continue
		}
		if !slices.Contains(d.Labels, l.key) {
			r.violation(d, fmt.Sprintf("label %q is not allowed", l.key))
			return attribute.Set{}, false
		}
		kvs = append(kvs, attribute.String(l.key, l.val))
	}
	return attribute.NewSet(kvs...), true
}

// violation panics on a NewTest registry so tests fail at the call site; in production it warns once per Def.
func (r *Registry) violation(d Def, reason string) {
	msg := fmt.Sprintf("metrics: dropped sample for %s: %s", d.Name, reason)
	if r.strict {
		panic(msg)
	}
	r.mu.Lock()
	_, seen := r.warned[d.Name]
	r.warned[d.Name] = struct{}{}
	logger := r.logger
	r.mu.Unlock()
	if !seen && logger != nil {
		logger.Warn(context.Background(), msg)
	}
}

func (r *Registry) int64Counter(d Def) (metric.Int64Counter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.counters[d.Name]; ok {
		return c, nil
	}
	c, err := r.meter.Int64Counter(d.Name, metric.WithUnit(d.Unit), metric.WithDescription(d.Question))
	if err != nil {
		return nil, err
	}
	r.counters[d.Name] = c
	return c, nil
}

func (r *Registry) float64Counter(d Def) (metric.Float64Counter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.floats[d.Name]; ok {
		return c, nil
	}
	c, err := r.meter.Float64Counter(d.Name, metric.WithUnit(d.Unit), metric.WithDescription(d.Question))
	if err != nil {
		return nil, err
	}
	r.floats[d.Name] = c
	return c, nil
}

func (r *Registry) histogram(d Def) (metric.Float64Histogram, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h, ok := r.hists[d.Name]; ok {
		return h, nil
	}
	h, err := r.meter.Float64Histogram(d.Name,
		metric.WithUnit(d.Unit),
		metric.WithDescription(d.Question),
		metric.WithExplicitBucketBoundaries(histogramBuckets...),
	)
	if err != nil {
		return nil, err
	}
	r.hists[d.Name] = h
	return h, nil
}

func (r *Registry) gauge(d Def) (*gaugeState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g, ok := r.gauges[d.Name]; ok {
		return g, nil
	}
	state := &gaugeState{}
	_, err := r.meter.Float64ObservableGauge(d.Name,
		metric.WithUnit(d.Unit),
		metric.WithDescription(d.Question),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			state.mu.RLock()
			defer state.mu.RUnlock()
			for _, s := range state.samples {
				o.Observe(s.value, metric.WithAttributeSet(s.attrs))
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}
	r.gauges[d.Name] = state
	return state, nil
}
