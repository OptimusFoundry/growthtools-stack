package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/reqctx"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// newRouter builds a router with the middleware chain of the real server.
func newRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	s := &Server{config: &config.Config{}, logger: observability.NewLogger()}
	r := gin.New()
	r.Use(s.middleware()...)
	r.GET("/probe", handler)
	return r
}

// spanParentProbe records whether the context that starts the server span is already cancelled.
type spanParentProbe struct {
	noop.TracerProvider
	cancelled *atomic.Bool
}

func (p spanParentProbe) Tracer(string, ...trace.TracerOption) trace.Tracer {
	return spanParentTracer{Tracer: noop.NewTracerProvider().Tracer(""), cancelled: p.cancelled}
}

type spanParentTracer struct {
	trace.Tracer
	cancelled *atomic.Bool
}

func (t spanParentTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if ctx.Err() != nil {
		t.cancelled.Store(true)
	}
	return t.Tracer.Start(ctx, name, opts...)
}

// The subtests run one after another because they replace the global tracer provider.
func TestMiddleware_RequestSurvivesClientDisconnect(t *testing.T) {
	tests := []struct {
		name         string
		cancelBefore bool
	}{
		{name: "client disconnects before the handler runs", cancelBefore: true},
		{name: "client stays connected", cancelBefore: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var spanParentCancelled atomic.Bool
			otel.SetTracerProvider(spanParentProbe{cancelled: &spanParentCancelled})

			reqCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelBefore {
				cancel()
			}

			var handlerErr error
			r := newRouter(func(c *gin.Context) {
				handlerErr = c.Request.Context().Err()
				c.Status(http.StatusNoContent)
			})
			req := httptest.NewRequestWithContext(reqCtx, http.MethodGet, "/probe", nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.NoError(t, handlerErr)
			assert.False(t, spanParentCancelled.Load(), "the server span starts from a live context")
			assert.Equal(t, http.StatusNoContent, w.Code)
		})
	}
}

func TestMiddleware_RequestIDReachesContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		header     string
		wantExact  string
		wantPrefix string
	}{
		{name: "a supplied ID is kept", header: "req-from-client-42", wantExact: "req-from-client-42"},
		{name: "a missing ID is generated", header: "", wantPrefix: "req-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var gotID string
			r := newRouter(func(c *gin.Context) {
				gotID = reqctx.GetRequestID(c.Request.Context())
				c.Status(http.StatusNoContent)
			})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/probe", nil)
			if tt.header != "" {
				req.Header.Set("X-Request-ID", tt.header)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.NotEmpty(t, gotID)
			if tt.wantExact != "" {
				assert.Equal(t, tt.wantExact, gotID)
			}
			if tt.wantPrefix != "" {
				assert.True(t, strings.HasPrefix(gotID, tt.wantPrefix), "got %q", gotID)
			}
			assert.Equal(t, gotID, w.Header().Get("X-Request-ID"))
		})
	}
}
