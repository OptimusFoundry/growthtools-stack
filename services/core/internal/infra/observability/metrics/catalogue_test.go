package metrics

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	platformmetrics "meerkat/platform/observability/metrics"
)

func TestCatalogue_ConsumerRetriesExhausted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		group     string
		wantValue float64
	}{
		{name: "counts one exhausted retry for the group", group: "g", wantValue: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			registry, testKit := platformmetrics.NewTest()
			registry.Add(ConsumerRetriesExhausted, 1, Group(tt.group))

			points := testKit.Collect(t)
			require.Len(t, points, 1)
			assert.Equal(t, "lp_consumer_retries_exhausted_total", points[0].Name)
			assert.Equal(t, tt.wantValue, points[0].Value)
			assert.Equal(t, map[string]string{"group": tt.group}, points[0].Attrs)

			assert.Equal(t, "lp_consumer_retries_exhausted_total", ConsumerRetriesExhausted.Name)
			assert.Equal(t, platformmetrics.Counter, ConsumerRetriesExhausted.Kind)
			assert.Equal(t, "1", ConsumerRetriesExhausted.Unit)
			assert.Equal(t, []string{"group"}, ConsumerRetriesExhausted.Labels)
			assert.Equal(t, "Meerkat", Namespace)
			assert.Contains(t, AllowedKeys, "group")

			catalogue := Catalogue()
			assert.Contains(t, catalogue, ConsumerRetriesExhausted)
			assert.Contains(t, catalogue, platformmetrics.HTTPRequests)
			assert.Contains(t, catalogue, platformmetrics.HTTPRequestDuration)
		})
	}
}
