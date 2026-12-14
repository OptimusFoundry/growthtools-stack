package metrics

import (
	"context"
	"fmt"
	"meerkat/platform/observability"
	"net/url"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

const meterName = "meerkat/platform/observability/metrics"

// New does not call otel.SetMeterProvider: the registry owns its Meter, so there is no second global.
func New(cfg observability.Config, extra ...sdkmetric.Reader) (*Registry, func(context.Context) error, error) {
	opts := []sdkmetric.Option{
		sdkmetric.WithResource(resource.NewSchemaless(attribute.String("service.name", cfg.ServiceName))),
	}

	if cfg.OTLPEndpoint != "" {
		exporterOpts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpointURL(cfg.OTLPEndpoint)}
		if u, err := url.Parse(cfg.OTLPEndpoint); err != nil || u.Scheme != "https" {
			exporterOpts = append(exporterOpts, otlpmetricgrpc.WithInsecure())
		}
		exporter, err := otlpmetricgrpc.New(context.Background(), exporterOpts...)
		if err != nil {
			return nil, nil, fmt.Errorf("create otlp metric exporter: %w", err)
		}
		var readerOpts []sdkmetric.PeriodicReaderOption
		if cfg.MetricsInterval > 0 {
			readerOpts = append(readerOpts, sdkmetric.WithInterval(cfg.MetricsInterval))
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter, readerOpts...)))
	}

	for _, rd := range extra {
		opts = append(opts, sdkmetric.WithReader(rd))
	}

	mp := sdkmetric.NewMeterProvider(opts...)
	return newRegistry(mp.Meter(meterName), false), mp.Shutdown, nil
}
