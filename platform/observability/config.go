package observability

import "time"

type Config struct {
	OTLPEndpoint string
	ServiceName  string
	SentryDSN    string

	MetricsInterval time.Duration
	GaugeInterval   time.Duration
}
