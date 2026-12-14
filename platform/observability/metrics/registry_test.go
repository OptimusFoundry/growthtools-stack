package metrics

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

var testProject = uuid.MustParse("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")

func findPoint(points []Point, name string) (Point, bool) {
	for _, p := range points {
		if p.Name == name {
			return p, true
		}
	}
	return Point{}, false
}

func labelForKey(k string) Label {
	switch k {
	case "project":
		return Project(testProject)
	case "connector":
		return Connector("slack")
	case "reason":
		return Reason("r")
	case "model":
		return Model("opus")
	case "status":
		return Status("ok")
	case "route":
		return Route("/x")
	case "method":
		return Method("GET")
	case "provider":
		return Provider("provider-a")
	}
	return Label{}
}

var floatTestDef = Def{Name: "lp_test_float_total", Kind: FloatCounter, Unit: "1", Question: "Test", Labels: []string{"project", "model"}}

func TestRegistry_RoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		emit      func(r *Registry)
		def       Def
		labels    []Label
		wantValue float64
	}{
		{
			name: "counter accumulates Add calls",
			emit: func(r *Registry) {
				r.Add(EventsReceived, 2, Connector("slack"), EventType("msg"), Status("accepted"))
				r.Add(EventsReceived, 3, Connector("slack"), EventType("msg"), Status("accepted"))
			},
			def:       EventsReceived,
			labels:    []Label{Connector("slack"), EventType("msg"), Status("accepted")},
			wantValue: 5,
		},
		{
			name: "float counter accumulates AddFloat calls",
			emit: func(r *Registry) {
				r.AddFloat(floatTestDef, 0.25, Project(testProject), Model("opus"))
				r.AddFloat(floatTestDef, 0.5, Project(testProject), Model("opus"))
			},
			def:       floatTestDef,
			labels:    []Label{Project(testProject), Model("opus")},
			wantValue: 0.75,
		},
		{
			name: "gauge reports the replaced sample",
			emit: func(r *Registry) {
				r.ReplaceGauge(Runs, []Sample{{Value: 4, Labels: []Label{Status("active")}}})
			},
			def:       Runs,
			labels:    []Label{Status("active")},
			wantValue: 4,
		},
		{
			name: "gauge with no labels",
			emit: func(r *Registry) {
				r.ReplaceGauge(OutboxUnpublished, []Sample{{Value: 0.42}})
			},
			def:       OutboxUnpublished,
			wantValue: 0.42,
		},
		{
			name: "histogram sums recorded values",
			emit: func(r *Registry) {
				r.Record(RunStartLatency, 1.5)
				r.Record(RunStartLatency, 2.5)
			},
			def:       RunStartLatency,
			labels:    nil,
			wantValue: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			require.NotNil(t, r)
			require.NotNil(t, tr)
			tt.emit(r)

			got, ok := tr.Value(t, tt.def, tt.labels...)
			require.True(t, ok)
			assert.InDelta(t, tt.wantValue, got, 1e-9)

			p, ok := findPoint(tr.Collect(t), tt.def.Name)
			require.True(t, ok)
			assert.Equal(t, tt.def.Name, p.Name)
		})
	}
}

func TestRegistry_HistogramCount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		values    []float64
		wantCount uint64
	}{
		{name: "count equals the number of Record calls", values: []float64{0.2, 3, 700}, wantCount: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			for _, v := range tt.values {
				r.Record(TimerLag, v, Project(testProject))
			}

			p, ok := findPoint(tr.Collect(t), TimerLag.Name)
			require.True(t, ok)
			assert.Equal(t, tt.wantCount, p.Count)
		})
	}
}

func TestRegistry_HistogramBuckets(t *testing.T) {
	t.Parallel()

	wantBounds := []float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800}
	hists := []Def{TimerLag, RunQueueWait, RunStartLatency, TurnDuration, DeliveryLatency, GatewayCallDuration, HTTPRequestDuration, ModelCallLatency}

	for _, d := range hists {
		t.Run(d.Name+" uses the contract bucket bounds", func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			ls := make([]Label, 0, len(d.Labels))
			for _, k := range d.Labels {
				ls = append(ls, labelForKey(k))
			}
			r.Record(d, 1, ls...)

			require.NotNil(t, tr.Reader)
			var rm metricdata.ResourceMetrics
			require.NoError(t, tr.Reader.Collect(context.Background(), &rm))

			var bounds []float64
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name != d.Name {
						continue
					}
					h, ok := m.Data.(metricdata.Histogram[float64])
					require.True(t, ok)
					require.Len(t, h.DataPoints, 1)
					bounds = h.DataPoints[0].Bounds
				}
			}
			assert.Equal(t, wantBounds, bounds)
		})
	}
}

func TestRegistry_EmptyValueLabelOmitted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		labels    []Label
		wantAttrs map[string]string
	}{
		{
			name:      "nil uuid and empty connector are omitted",
			labels:    []Label{Connection(uuid.Nil), Connector(""), Status("accepted")},
			wantAttrs: map[string]string{"status": "accepted"},
		},
		{
			name:      "non-empty labels are kept",
			labels:    []Label{Connector("slack"), Status("accepted")},
			wantAttrs: map[string]string{"connector": "slack", "status": "accepted"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			r.Add(EventsReceived, 1, tt.labels...)

			p, ok := findPoint(tr.Collect(t), EventsReceived.Name)
			require.True(t, ok)
			assert.Equal(t, tt.wantAttrs, p.Attrs)
		})
	}
}

func TestRegistry_ViolationsPanicOnTestRegistry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		call func(r *Registry)
	}{
		{"Add on a histogram def", func(r *Registry) { r.Add(TimerLag, 1) }},
		{"Add on a gauge def", func(r *Registry) { r.Add(Runs, 1) }},
		{"Add on a float counter def", func(r *Registry) { r.Add(floatTestDef, 1) }},
		{"AddFloat on an int counter def", func(r *Registry) { r.AddFloat(EventsReceived, 1) }},
		{"Record on a counter def", func(r *Registry) { r.Record(EventsReceived, 1) }},
		{"Record on a gauge def", func(r *Registry) { r.Record(Runs, 1) }},
		{"ReplaceGauge on a counter def", func(r *Registry) { r.ReplaceGauge(EventsReceived, nil) }},
		{"ReplaceGauge on a histogram def", func(r *Registry) { r.ReplaceGauge(TimerLag, nil) }},
		{"Add with a label key not in the def", func(r *Registry) { r.Add(EventsReceived, 1, Project(testProject)) }},
		{"AddFloat with a label key not in the def", func(r *Registry) { r.AddFloat(floatTestDef, 1, Status("ok")) }},
		{"Record with a label key not in the def", func(r *Registry) { r.Record(TimerLag, 1, Model("opus")) }},
		{"Add with an account label no def allows", func(r *Registry) { r.Add(EventsReceived, 1, Account(testProject)) }},
		{
			"ReplaceGauge sample with a label key not in the def",
			func(r *Registry) {
				r.ReplaceGauge(Runs, []Sample{{Value: 1, Labels: []Label{Project(testProject)}}})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+" panics", func(t *testing.T) {
			t.Parallel()

			r, _ := NewTest()
			assert.Panics(t, func() { tt.call(r) })
		})
	}
}

func TestRegistry_NilReceiverIsNoop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		call func(r *Registry)
	}{
		{"Add", func(r *Registry) { r.Add(EventsReceived, 1, Status("ok")) }},
		{"AddFloat", func(r *Registry) { r.AddFloat(floatTestDef, 1) }},
		{"Record", func(r *Registry) { r.Record(TimerLag, 1) }},
		{"ReplaceGauge", func(r *Registry) { r.ReplaceGauge(Runs, []Sample{{Value: 1}}) }},
		{"wrong-kind Add", func(r *Registry) { r.Add(TimerLag, 1) }},
	}

	for _, tt := range tests {
		t.Run(tt.name+" on a nil registry does nothing", func(t *testing.T) {
			t.Parallel()

			var r *Registry
			assert.NotPanics(t, func() { tt.call(r) })
		})
	}
}

func TestRegistry_ReplaceGauge(t *testing.T) {
	t.Parallel()

	active := Sample{Value: 3, Labels: []Label{Status("active")}}
	cooldown := Sample{Value: 1, Labels: []Label{Status("cooldown")}}

	tests := []struct {
		name        string
		first       []Sample
		second      []Sample
		wantPresent map[string]float64
		wantAbsent  []string
	}{
		{
			name:        "series missing from the latest call disappears",
			first:       []Sample{active, cooldown},
			second:      []Sample{active},
			wantPresent: map[string]float64{"active": 3},
			wantAbsent:  []string{"cooldown"},
		},
		{
			name:        "present series takes the new value",
			first:       []Sample{active},
			second:      []Sample{{Value: 0, Labels: []Label{Status("active")}}},
			wantPresent: map[string]float64{"active": 0},
		},
		{
			name:       "empty replacement drops every series",
			first:      []Sample{active, cooldown},
			second:     []Sample{},
			wantAbsent: []string{"active", "cooldown"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			r.ReplaceGauge(Runs, tt.first)
			r.ReplaceGauge(Runs, tt.second)

			for status, want := range tt.wantPresent {
				got, ok := tr.Value(t, Runs, Status(status))
				require.True(t, ok, status)
				assert.InDelta(t, want, got, 1e-9, status)
			}
			for _, status := range tt.wantAbsent {
				_, ok := tr.Value(t, Runs, Status(status))
				assert.False(t, ok, status)
			}
		})
	}
}

func TestRegistry_ReplaceGaugeCopiesSlice(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want float64
	}{
		{name: "mutating the caller slice after the call does not change the gauge", want: 7},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, tr := NewTest()
			samples := []Sample{{Value: tt.want, Labels: []Label{Status("active")}}}
			r.ReplaceGauge(Runs, samples)
			samples[0].Value = 99

			got, ok := tr.Value(t, Runs, Status("active"))
			require.True(t, ok)
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}
}
