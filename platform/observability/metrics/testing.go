package metrics

import (
	"context"
	"maps"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type Test struct{ Reader *sdkmetric.ManualReader }

type Point struct {
	Name  string
	Attrs map[string]string
	Value float64
	Count uint64
}

func NewTest() (*Registry, *Test) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	return newRegistry(mp.Meter(meterName), true), &Test{Reader: reader}
}

func (t *Test) Collect(tb testing.TB) []Point {
	tb.Helper()

	var rm metricdata.ResourceMetrics
	if err := t.Reader.Collect(context.Background(), &rm); err != nil {
		tb.Fatalf("collect metrics: %v", err)
	}

	var points []Point
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch data := m.Data.(type) {
			case metricdata.Sum[int64]:
				for _, dp := range data.DataPoints {
					points = append(points, Point{Name: m.Name, Attrs: attrMap(dp.Attributes), Value: float64(dp.Value)})
				}
			case metricdata.Sum[float64]:
				for _, dp := range data.DataPoints {
					points = append(points, Point{Name: m.Name, Attrs: attrMap(dp.Attributes), Value: dp.Value})
				}
			case metricdata.Gauge[float64]:
				for _, dp := range data.DataPoints {
					points = append(points, Point{Name: m.Name, Attrs: attrMap(dp.Attributes), Value: dp.Value})
				}
			case metricdata.Histogram[float64]:
				for _, dp := range data.DataPoints {
					points = append(points, Point{Name: m.Name, Attrs: attrMap(dp.Attributes), Value: dp.Sum, Count: dp.Count})
				}
			}
		}
	}
	return points
}

func (t *Test) Value(tb testing.TB, d Def, ls ...Label) (float64, bool) {
	tb.Helper()

	want := map[string]string{}
	for _, l := range ls {
		if l.val != "" {
			want[l.key] = l.val
		}
	}
	for _, p := range t.Collect(tb) {
		if p.Name == d.Name && maps.Equal(p.Attrs, want) {
			return p.Value, true
		}
	}
	return 0, false
}

func attrMap(set attribute.Set) map[string]string {
	m := make(map[string]string, set.Len())
	for _, kv := range set.ToSlice() {
		m[string(kv.Key)] = kv.Value.Emit()
	}
	return m
}
