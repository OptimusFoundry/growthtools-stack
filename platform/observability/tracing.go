package observability

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "meerkat/platform/observability"

// InitTracing is the one sanctioned global setter (A-2): OTel's API is built on globals.
func InitTracing(ctx context.Context, cfg Config, extra ...sdktrace.TracerProviderOption) (func(context.Context) error, error) {
	tp, err := newTracerProvider(cfg, extra...)
	if err != nil {
		return nil, err
	}
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return tp.Shutdown, nil
}

func newTracerProvider(cfg Config, extra ...sdktrace.TracerProviderOption) (*sdktrace.TracerProvider, error) {
	res := resource.NewSchemaless(attribute.String("service.name", cfg.ServiceName))

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())),
		sdktrace.WithResource(res),
		sdktrace.WithIDGenerator(xrayIDGenerator{now: time.Now}),
	}

	if cfg.OTLPEndpoint != "" {
		exporterOpts := []otlptracegrpc.Option{otlptracegrpc.WithEndpointURL(cfg.OTLPEndpoint)}
		if u, err := url.Parse(cfg.OTLPEndpoint); err != nil || u.Scheme != "https" {
			exporterOpts = append(exporterOpts, otlptracegrpc.WithInsecure())
		}
		exporter, err := otlptracegrpc.New(context.Background(), exporterOpts...)
		if err != nil {
			return nil, fmt.Errorf("create otlp trace exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exporter))
	}

	opts = append(opts, extra...)
	return sdktrace.NewTracerProvider(opts...), nil
}

// xrayIDGenerator puts the epoch seconds in the first 4 trace id bytes; the awsxray
// exporter rejects any other trace id.
type xrayIDGenerator struct{ now func() time.Time }

var _ sdktrace.IDGenerator = xrayIDGenerator{}

func (g xrayIDGenerator) NewIDs(ctx context.Context) (trace.TraceID, trace.SpanID) {
	var tid trace.TraceID
	binary.BigEndian.PutUint32(tid[:4], uint32(g.now().Unix()))
	for {
		if _, err := rand.Read(tid[4:]); err == nil && !allZero(tid[4:]) {
			break
		}
	}
	return tid, g.NewSpanID(ctx, tid)
}

func (g xrayIDGenerator) NewSpanID(_ context.Context, _ trace.TraceID) trace.SpanID {
	var sid trace.SpanID
	for {
		if _, err := rand.Read(sid[:]); err == nil && sid.IsValid() {
			return sid
		}
	}
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func tracer() trace.Tracer {
	return otel.Tracer(tracerName)
}

func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return tracer().Start(ctx, name, trace.WithAttributes(attrs...))
}

// ContextWithTraceID continues an existing trace (e.g. one persisted with an
// outbox row) so downstream spans and logs share its id.
func ContextWithTraceID(ctx context.Context, traceID string) (context.Context, error) {
	if len(traceID) != 32 || traceID != strings.ToLower(traceID) {
		return ctx, errors.New("trace id must be 32 lowercase hex characters")
	}
	tid, err := trace.TraceIDFromHex(traceID)
	if err != nil {
		return ctx, fmt.Errorf("invalid trace id: %w", err)
	}

	var sid trace.SpanID
	if _, err := rand.Read(sid[:]); err != nil {
		return ctx, fmt.Errorf("generate span id: %w", err)
	}
	if !sid.IsValid() {
		sid[0] = 1
	}

	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	return trace.ContextWithRemoteSpanContext(ctx, sc), nil
}

func TraceIDFromContext(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.TraceID().String()
}
