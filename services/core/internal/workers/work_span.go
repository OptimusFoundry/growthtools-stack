package workers

import (
	"context"

	"meerkat/platform/observability"
)

// startWorkSpan keeps the trace of ctx, or starts a span when ctx has none, so that an
// outbox insert from a ticker has a trace ID. It returns the context and the function that ends
// the span.
func startWorkSpan(ctx context.Context, name string) (context.Context, func()) {
	if observability.TraceIDFromContext(ctx) != "" {
		return ctx, func() {}
	}
	spanCtx, span := observability.StartSpan(ctx, name)
	return spanCtx, func() { span.End() }
}
