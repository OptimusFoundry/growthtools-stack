package kafka

import (
	"context"
	"strings"
	"sync"

	"meerkat/platform/observability"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	HeaderTraceparent = "traceparent"
	HeaderTraceID     = "trace_id"
)

// InjectTrace uses propagation.TraceContext directly rather than the global
// propagator so behaviour does not depend on process-wide OTel setup.
func InjectTrace(ctx context.Context, headers []kafka.Header) []kafka.Header {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return headers
	}

	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	traceparent := carrier.Get(HeaderTraceparent)
	if traceparent == "" {
		return headers
	}

	out := make([]kafka.Header, 0, len(headers)+2)
	for _, h := range headers {
		if strings.EqualFold(h.Key, HeaderTraceparent) || strings.EqualFold(h.Key, HeaderTraceID) {
			continue
		}
		out = append(out, h)
	}
	return append(out,
		kafka.Header{Key: HeaderTraceparent, Value: []byte(traceparent)},
		kafka.Header{Key: HeaderTraceID, Value: []byte(observability.TraceIDFromContext(ctx))},
	)
}

func ExtractTrace(ctx context.Context, headers []kafka.Header) context.Context {
	carrier := propagation.MapCarrier{}
	for _, h := range headers {
		if strings.EqualFold(h.Key, HeaderTraceparent) {
			carrier.Set(HeaderTraceparent, string(h.Value))
			break
		}
	}
	if carrier.Get(HeaderTraceparent) == "" {
		return ctx
	}

	extracted := propagation.TraceContext{}.Extract(ctx, carrier)
	if !trace.SpanContextFromContext(extracted).IsValid() {
		return ctx
	}
	return extracted
}

func StartConsumeSpan(ctx context.Context, msg kafka.Message) (context.Context, func(err error)) {
	ctx = ExtractTrace(ctx, msg.Headers)
	ctx, span := observability.StartSpan(ctx, msg.Topic+" process",
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.destination.name", msg.Topic),
		attribute.Int("messaging.kafka.partition", msg.Partition),
		attribute.Int64("messaging.kafka.offset", msg.Offset),
	)

	var once sync.Once
	return ctx, func(err error) {
		once.Do(func() {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
		})
	}
}
