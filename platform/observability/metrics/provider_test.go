package metrics

import (
	"context"
	"meerkat/platform/observability"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestNew(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		cfg          observability.Config
		withReader   bool
		wantExported bool
	}{
		{
			name: "empty endpoint and no reader returns a usable registry",
			cfg:  observability.Config{ServiceName: "meerkat-test"},
		},
		{
			name: "unreachable endpoint returns without blocking",
			cfg: observability.Config{
				ServiceName:     "meerkat-test",
				OTLPEndpoint:    "http://127.0.0.1:1",
				MetricsInterval: time.Hour,
			},
		},
		{
			name:         "extra manual reader exports a recorded counter",
			cfg:          observability.Config{ServiceName: "meerkat-test"},
			withReader:   true,
			wantExported: true,
		},
		{
			name: "extra reader alongside an unreachable endpoint still exports",
			cfg: observability.Config{
				ServiceName:     "meerkat-test",
				OTLPEndpoint:    "http://127.0.0.1:1",
				MetricsInterval: time.Hour,
			},
			withReader:   true,
			wantExported: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var extra []sdkmetric.Reader
			reader := sdkmetric.NewManualReader()
			if tt.withReader {
				extra = append(extra, reader)
			}

			type result struct {
				reg      *Registry
				shutdown func(context.Context) error
				err      error
			}
			done := make(chan result, 1)
			go func() {
				reg, shutdown, err := New(tt.cfg, extra...)
				done <- result{reg, shutdown, err}
			}()

			var res result
			select {
			case res = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("New blocked")
			}
			require.NoError(t, res.err)
			require.NotNil(t, res.reg)
			require.NotNil(t, res.shutdown)

			res.reg.Add(EventsReceived, 2, Connector("slack"), Status("accepted"))

			if tt.wantExported {
				var rm metricdata.ResourceMetrics
				require.NoError(t, reader.Collect(context.Background(), &rm))
				var total int64
				for _, sm := range rm.ScopeMetrics {
					for _, m := range sm.Metrics {
						if m.Name != EventsReceived.Name {
							continue
						}
						sum, ok := m.Data.(metricdata.Sum[int64])
						require.True(t, ok)
						for _, dp := range sum.DataPoints {
							total += dp.Value
						}
					}
				}
				assert.Equal(t, int64(2), total)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = res.shutdown(ctx)
		})
	}
}
