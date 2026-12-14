package events

import (
	"context"
	"fmt"
	"meerkat/platform/observability"
	"net/url"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
)

// New does not set a global LoggerProvider: the emitter owns its provider, so there is no second global.
func New(cfg observability.Config) (*Emitter, func(context.Context) error, error) {
	if cfg.OTLPEndpoint == "" {
		return newEmitter(nil, cfg.ServiceName, false), func(context.Context) error { return nil }, nil
	}

	opts := []otlploggrpc.Option{otlploggrpc.WithEndpointURL(cfg.OTLPEndpoint)}
	if u, err := url.Parse(cfg.OTLPEndpoint); err != nil || u.Scheme != "https" {
		opts = append(opts, otlploggrpc.WithInsecure())
	}
	exporter, err := otlploggrpc.New(context.Background(), opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("create otlp log exporter: %w", err)
	}

	provider := sdklog.NewLoggerProvider(
		sdklog.WithResource(resource.NewSchemaless(attribute.String("service.name", cfg.ServiceName))),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)),
	)
	return newEmitter(provider.Logger(loggerScopeName), cfg.ServiceName, false), provider.Shutdown, nil
}
