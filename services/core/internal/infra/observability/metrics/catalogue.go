package metrics

import platformmetrics "meerkat/platform/observability/metrics"

const Namespace = "Meerkat"

// ConsumerRetriesExhausted counts messages that used all their retries.
var ConsumerRetriesExhausted = platformmetrics.Def{
	Name:   "lp_consumer_retries_exhausted_total",
	Kind:   platformmetrics.Counter,
	Unit:   "1",
	Labels: []string{"group"},
}

func Catalogue() []platformmetrics.Def {
	return []platformmetrics.Def{
		ConsumerRetriesExhausted,
		platformmetrics.HTTPRequests, platformmetrics.HTTPRequestDuration,
	}
}
