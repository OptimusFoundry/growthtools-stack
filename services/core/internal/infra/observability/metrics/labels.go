package metrics

import platformmetrics "meerkat/platform/observability/metrics"

var AllowedKeys = []string{"group"}

func Group(s string) platformmetrics.Label { return platformmetrics.NewLabel("group", s) }
