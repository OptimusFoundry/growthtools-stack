package observability

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/zap/zapcore"
)

// A recording global provider must exist before any parallel test starts; without one the
// tracer is a no-op and spans reuse the parent's ids. Set once here to avoid racing on the global.
var spanRecorder = tracetest.NewSpanRecorder()

func TestMain(m *testing.M) {
	if _, err := InitTracing(context.Background(), Config{}, sdktrace.WithSpanProcessor(spanRecorder)); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

const traceTestInboundTraceID = "0af7651916cd43dd8448eb211c80319c"

func TestStartSpan_TraceID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "trace id is 32 lowercase hex after StartSpan",
			check: func(t *testing.T) {
				ctx, span := StartSpan(context.Background(), "op")
				defer span.End()
				assert.Regexp(t, traceIDPattern, TraceIDFromContext(ctx))
			},
		},
		{
			name: "child span shares the parent trace id",
			check: func(t *testing.T) {
				parentCtx, parent := StartSpan(context.Background(), "parent")
				defer parent.End()
				childCtx, child := StartSpan(parentCtx, "child")
				defer child.End()

				require.Regexp(t, traceIDPattern, TraceIDFromContext(parentCtx))
				assert.Equal(t, TraceIDFromContext(parentCtx), TraceIDFromContext(childCtx))
				assert.NotEqual(t, parent.SpanContext().SpanID(), child.SpanContext().SpanID())
			},
		},
		{
			name: "empty string when context holds no span",
			check: func(t *testing.T) {
				assert.Equal(t, "", TraceIDFromContext(context.Background()))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

func TestMiddleware_TraceHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		path        string
		traceparent string
		wantHeader  bool
		wantTraceID string
	}{
		{
			name:        "response X-Trace-ID equals the inbound traceparent trace id",
			path:        "/ping",
			traceparent: "00-" + traceTestInboundTraceID + "-b7ad6b7169203331-01",
			wantHeader:  true,
			wantTraceID: traceTestInboundTraceID,
		},
		{
			name:       "fresh 32-hex trace id when no traceparent is sent",
			path:       "/ping",
			wantHeader: true,
		},
		{
			name:       "health endpoint carries no X-Trace-ID",
			path:       "/health",
			wantHeader: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			buf := &obsSyncBuffer{}
			r := gin.New()
			r.Use(Middleware(NewLoggerTo(buf, zapcore.InfoLevel)))
			r.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })
			r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.traceparent != "" {
				req.Header.Set("traceparent", tt.traceparent)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			got := w.Header().Get("X-Trace-ID")
			if !tt.wantHeader {
				assert.Empty(t, got)
				return
			}
			require.Regexp(t, traceIDPattern, got)
			if tt.wantTraceID != "" {
				assert.Equal(t, tt.wantTraceID, got)
			}
		})
	}
}

func TestContextWithTraceID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		traceID string
		wantErr bool
	}{
		{name: "valid 32-hex id yields a ctx carrying that trace id", traceID: traceTestInboundTraceID},
		{name: "empty id is rejected", traceID: "", wantErr: true},
		{name: "non-hex id is rejected", traceID: "zzf7651916cd43dd8448eb211c80319c", wantErr: true},
		{name: "wrong-length id is rejected", traceID: "0af7651916cd43dd", wantErr: true},
		{name: "all-zero id is rejected", traceID: "00000000000000000000000000000000", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, err := ContextWithTraceID(context.Background(), tt.traceID)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.traceID, TraceIDFromContext(ctx))
		})
	}
}

func TestNewTracerProvider(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "builds without an exporter when OTLP endpoint is empty",
			cfg:  Config{ServiceName: "meerkat-test"},
		},
		{
			name: "builds with an OTLP exporter and no reachable collector",
			cfg:  Config{ServiceName: "meerkat-test", OTLPEndpoint: "http://127.0.0.1:4317"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tp, err := newTracerProvider(tt.cfg)
			require.NoError(t, err)
			require.NotNil(t, tp)
			assert.NoError(t, tp.Shutdown(context.Background()))
		})
	}

	t.Run("spans get trace ids that begin with the current epoch", func(t *testing.T) {
		t.Parallel()

		before := uint32(time.Now().Unix())
		tp, err := newTracerProvider(Config{ServiceName: "meerkat-test"})
		require.NoError(t, err)

		_, span := tp.Tracer("t").Start(context.Background(), "s")
		tid := span.SpanContext().TraceID()
		span.End()
		after := uint32(time.Now().Unix())

		got := binary.BigEndian.Uint32(tid[:4])
		assert.GreaterOrEqual(t, got, before)
		assert.LessOrEqual(t, got, after)
		assert.NoError(t, tp.Shutdown(context.Background()))
	})
}

func TestXRayIDGenerator(t *testing.T) {
	t.Parallel()

	fixed := time.Unix(1764900000, 0)
	g := xrayIDGenerator{now: func() time.Time { return fixed }}

	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "trace id starts with the current unix seconds",
			check: func(t *testing.T) {
				tid, sid := g.NewIDs(context.Background())
				assert.Equal(t, uint32(fixed.Unix()), binary.BigEndian.Uint32(tid[:4]))
				assert.True(t, tid.IsValid())
				assert.True(t, sid.IsValid())
			},
		},
		{
			name: "two calls give different trace ids",
			check: func(t *testing.T) {
				first, _ := g.NewIDs(context.Background())
				second, _ := g.NewIDs(context.Background())
				assert.NotEqual(t, first, second)
				assert.Equal(t, first[:4], second[:4])
			},
		},
		{
			name: "a new span id is valid",
			check: func(t *testing.T) {
				tid, _ := g.NewIDs(context.Background())
				assert.True(t, g.NewSpanID(context.Background(), tid).IsValid())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.check(t)
		})
	}
}

func TestMiddleware_PanicRecovery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		handler    gin.HandlerFunc
		wantStatus int
		wantSpan   bool
		wantErr    bool
		wantLog    bool
	}{
		{
			name:       "a panicking handler returns 500, logs the recovery and records an errored span",
			path:       "/mw-panic",
			handler:    func(c *gin.Context) { panic("boom") },
			wantStatus: http.StatusInternalServerError,
			wantSpan:   true, wantErr: true, wantLog: true,
		},
		{
			name:       "a healthy handler returns 200 with an unset span status and no recovery log",
			path:       "/mw-ok",
			handler:    func(c *gin.Context) { c.Status(http.StatusOK) },
			wantStatus: http.StatusOK,
			wantSpan:   true,
		},
		{
			name:       "a panic on /health is recovered to 500 without a span",
			path:       "/health",
			handler:    func(c *gin.Context) { panic("boom") },
			wantStatus: http.StatusInternalServerError,
			wantLog:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			buf := &obsSyncBuffer{}
			r := gin.New()
			r.Use(Middleware(NewLoggerTo(buf, zapcore.InfoLevel)))
			r.GET(tt.path, tt.handler)

			w := httptest.NewRecorder()
			require.NotPanics(t, func() {
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			})

			assert.Equal(t, tt.wantStatus, w.Code)

			var spans []sdktrace.ReadOnlySpan
			for _, s := range spanRecorder.Ended() {
				if s.Name() == "GET "+tt.path {
					spans = append(spans, s)
				}
			}
			if !tt.wantSpan {
				assert.Empty(t, spans)
			} else {
				require.Len(t, spans, 1)
				assert.Contains(t, spans[0].Attributes(), attribute.Int("http.response.status_code", tt.wantStatus))
				if tt.wantErr {
					assert.Equal(t, codes.Error, spans[0].Status().Code)
				} else {
					assert.Equal(t, codes.Unset, spans[0].Status().Code)
				}
			}

			if tt.wantLog {
				line := obsFindLine(t, buf.String(), "Recovered from panic")
				assert.Equal(t, "error", line["level"])
			} else {
				assert.NotContains(t, buf.String(), "Recovered from panic")
			}
		})
	}
}
