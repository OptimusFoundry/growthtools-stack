package config

import (
	"errors"
	"time"

	"meerkat/platform/observability"
)

func LoadObservability(defaultServiceName string) (observability.Config, error) {
	var cfg observability.Config
	var err error
	cfg.OTLPEndpoint = GetEnvWithDefault("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	cfg.ServiceName = GetEnvWithDefault("OTEL_SERVICE_NAME", defaultServiceName)
	cfg.SentryDSN = GetEnvWithDefault("SENTRY_DSN_BACKEND", "")
	if cfg.MetricsInterval, err = time.ParseDuration(GetEnvWithDefault("OTEL_METRIC_EXPORT_INTERVAL", "30s")); err != nil || cfg.MetricsInterval <= 0 {
		return observability.Config{}, errors.New("OTEL_METRIC_EXPORT_INTERVAL must be a positive duration")
	}
	if cfg.GaugeInterval, err = time.ParseDuration(GetEnvWithDefault("OPS_GAUGE_INTERVAL", "30s")); err != nil || cfg.GaugeInterval <= 0 {
		return observability.Config{}, errors.New("OPS_GAUGE_INTERVAL must be a positive duration")
	}
	return cfg, nil
}
