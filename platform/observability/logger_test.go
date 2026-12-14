package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap/zapcore"

	"meerkat/platform/observability/mocks"
)

func TestGetDeviceType(t *testing.T) {
	tests := []struct {
		name             string
		userAgent        string
		cloudFrontMobile string
		want             string
	}{
		{
			name:             "CloudFront mobile header takes precedence",
			userAgent:        "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
			cloudFrontMobile: "true",
			want:             "mobile",
		},
		{
			name:      "iPhone detected as mobile",
			userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X)",
			want:      "mobile",
		},
		{
			name:      "Android mobile detected as mobile",
			userAgent: "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36",
			want:      "mobile",
		},
		{
			name:      "iPad detected as tablet",
			userAgent: "Mozilla/5.0 (iPad; CPU OS 16_0 like Mac OS X)",
			want:      "tablet",
		},
		{
			name:      "Android tablet detected as tablet",
			userAgent: "Mozilla/5.0 (Linux; Android 13; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			want:      "tablet",
		},
		{
			name:      "Samsung Smart TV detected",
			userAgent: "Mozilla/5.0 (SMART-TV; Linux; Tizen 6.0)",
			want:      "smarttv",
		},
		{
			name:      "Roku detected as smarttv",
			userAgent: "Roku/DVP-9.10 (519.10E04111A)",
			want:      "smarttv",
		},
		{
			name:      "WebOS TV detected",
			userAgent: "Mozilla/5.0 (Web0S; Linux/SmartTV) AppleWebKit/537.36",
			want:      "smarttv",
		},
		{
			name:      "Windows desktop",
			userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			want:      "desktop",
		},
		{
			name:      "Mac desktop",
			userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			want:      "desktop",
		},
		{
			name:      "Empty user agent returns unknown",
			userAgent: "",
			want:      "unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			c.Request.Header.Set("User-Agent", tt.userAgent)
			if tt.cloudFrontMobile != "" {
				c.Request.Header.Set("CloudFront-Is-Mobile-Viewer", tt.cloudFrontMobile)
			}

			got := GetDeviceType(c)
			if got != tt.want {
				t.Errorf("GetDeviceType() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetDeviceOS(t *testing.T) {
	tests := []struct {
		name      string
		userAgent string
		want      string
	}{
		{
			name:      "Android phone",
			userAgent: "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36",
			want:      "android",
		},
		{
			name:      "Android tablet",
			userAgent: "Mozilla/5.0 (Linux; Android 13; SM-X710) AppleWebKit/537.36",
			want:      "android",
		},
		{
			name:      "iPhone",
			userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X)",
			want:      "ios",
		},
		{
			name:      "iPad",
			userAgent: "Mozilla/5.0 (iPad; CPU OS 16_0 like Mac OS X)",
			want:      "ios",
		},
		{
			name:      "iPod",
			userAgent: "Mozilla/5.0 (iPod touch; CPU iPhone OS 15_0 like Mac OS X)",
			want:      "ios",
		},
		{
			name:      "Windows desktop",
			userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
			want:      "other",
		},
		{
			name:      "Mac desktop",
			userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
			want:      "other",
		},
		{
			name:      "Linux desktop",
			userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36",
			want:      "other",
		},
		{
			name:      "Empty user agent",
			userAgent: "",
			want:      "other",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			c.Request.Header.Set("User-Agent", tt.userAgent)

			got := GetDeviceOS(c)
			if got != tt.want {
				t.Errorf("GetDeviceOS() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetRealClientIP(t *testing.T) {
	tests := []struct {
		name              string
		cloudFrontAddress string
		fallbackIP        string
		want              string
	}{
		{
			name:              "CloudFront header with port",
			cloudFrontAddress: "203.0.113.50:12345",
			want:              "203.0.113.50",
		},
		{
			name:              "CloudFront header IPv6 with port",
			cloudFrontAddress: "2001:db8::1:54321",
			want:              "2001:db8::1",
		},
		{
			name:              "No CloudFront header uses fallback",
			cloudFrontAddress: "",
			fallbackIP:        "192.168.1.1",
			want:              "192.168.1.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.cloudFrontAddress != "" {
				c.Request.Header.Set("CloudFront-Viewer-Address", tt.cloudFrontAddress)
			}
			if tt.fallbackIP != "" {
				c.Request.RemoteAddr = tt.fallbackIP + ":8080"
			}

			got := GetRealClientIP(c)
			if got != tt.want {
				t.Errorf("GetRealClientIP() = %v, want %v", got, tt.want)
			}
		})
	}
}

func obsFindLine(t *testing.T, out, msg string) map[string]any {
	t.Helper()
	for _, raw := range strings.Split(strings.TrimSpace(out), "\n") {
		if raw == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &m), "line is not JSON: %q", raw)
		if m["msg"] == msg {
			return m
		}
	}
	require.FailNow(t, "log line not found", "msg %q in %q", msg, out)
	return nil
}

func TestLogger_Metrics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "metrics line carries ctx fields, trace id and drops redacted keys"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buf := &obsSyncBuffer{}
			l := NewLoggerTo(buf, zapcore.InfoLevel)
			ctx, span := StartSpan(context.Background(), "metrics")
			defer span.End()
			ctx = WithFields(ctx,
				Field{Key: KeyAccountID, Value: "acc-metrics"},
				Field{Key: "body", Value: "metrics-body-value"},
			)

			l.Metrics(ctx, MetricField{Key: "status", Value: 200})

			require.NotEmpty(t, buf.String(), "logger wrote nothing to the supplied writer")
			line := obsFindLine(t, buf.String(), "Metrics")
			assert.Equal(t, "acc-metrics", line[KeyAccountID])
			assert.Equal(t, TraceIDFromContext(ctx), line[KeyTraceID])
			assert.Equal(t, xrayTraceID(trace.SpanContextFromContext(ctx).TraceID()), line[KeyXRayTraceID])
			assert.EqualValues(t, 200, line["status"])
			assert.NotContains(t, buf.String(), "metrics-body-value")
		})
	}
}

func TestMiddleware_RequestLogTraceID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		traceparent string
	}{
		{name: "request line trace_id equals response X-Trace-ID for a fresh trace"},
		{
			name:        "request line trace_id equals response X-Trace-ID for an inbound traceparent",
			traceparent: "00-" + traceTestInboundTraceID + "-b7ad6b7169203331-01",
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

			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			if tt.traceparent != "" {
				req.Header.Set("traceparent", tt.traceparent)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			headerID := w.Header().Get("X-Trace-ID")
			require.Regexp(t, traceIDPattern, headerID)
			line := obsFindLine(t, buf.String(), "Request processed")
			assert.Equal(t, headerID, line[KeyTraceID])
			tid, err := trace.TraceIDFromHex(headerID)
			require.NoError(t, err)
			assert.Equal(t, xrayTraceID(tid), line[KeyXRayTraceID])
			if tt.traceparent != "" {
				assert.Equal(t, "1-0af76519-16cd43dd8448eb211c80319c", line[KeyXRayTraceID])
			}
		})
	}
}

func TestXRayTraceID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		hex  string
		want string
	}{
		{
			name: "splits the trace id after the first 8 hex characters",
			hex:  traceTestInboundTraceID,
			want: "1-0af76519-16cd43dd8448eb211c80319c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			id, err := trace.TraceIDFromHex(tt.hex)
			require.NoError(t, err)
			assert.Equal(t, tt.want, xrayTraceID(id))
		})
	}
}

func TestLogger_XRayTraceID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		withSpan bool
		stale    bool
		log      func(l *Logger, ctx context.Context)
		msg      string
	}{
		{
			name:     "an info line with a span carries both ids",
			withSpan: true,
			log:      func(l *Logger, ctx context.Context) { l.Info(ctx, "with span") },
			msg:      "with span",
		},
		{
			name:     "an error line with a span carries both ids",
			withSpan: true,
			log:      func(l *Logger, ctx context.Context) { l.Error(ctx, "with span", errors.New("x")) },
			msg:      "with span",
		},
		{
			name: "a line without a span carries neither id",
			log:  func(l *Logger, ctx context.Context) { l.Info(ctx, "no span") },
			msg:  "no span",
		},
		{
			name:     "a context xray_trace_id field is replaced by the span value",
			withSpan: true,
			stale:    true,
			log:      func(l *Logger, ctx context.Context) { l.Info(ctx, "stale field") },
			msg:      "stale field",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buf := &obsSyncBuffer{}
			l := NewLoggerTo(buf, zapcore.InfoLevel)
			ctx := context.Background()
			if tt.withSpan {
				var span trace.Span
				ctx, span = StartSpan(ctx, "x")
				defer span.End()
			}
			if tt.stale {
				ctx = WithFields(ctx, Field{Key: KeyXRayTraceID, Value: "stale-xray-id"})
			}

			tt.log(l, ctx)

			line := obsFindLine(t, buf.String(), tt.msg)
			if !tt.withSpan {
				assert.NotContains(t, line, KeyTraceID)
				assert.NotContains(t, line, KeyXRayTraceID)
				return
			}
			assert.Equal(t, TraceIDFromContext(ctx), line[KeyTraceID])
			assert.Equal(t, xrayTraceID(trace.SpanContextFromContext(ctx).TraceID()), line[KeyXRayTraceID])
			assert.NotContains(t, buf.String(), "stale-xray-id")
		})
	}
}

type obsCtxKey struct{}

func TestLogger_ErrorReporter(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")

	tests := []struct {
		name       string
		withMock   bool
		wantReport bool
		log        func(l *Logger, ctx context.Context)
		wantMsg    string
	}{
		{
			name:       "Error reports once after the line is written",
			withMock:   true,
			wantReport: true,
			log:        func(l *Logger, ctx context.Context) { l.Error(ctx, "failed op", boom) },
			wantMsg:    "failed op",
		},
		{
			name:     "Info does not report",
			withMock: true,
			log:      func(l *Logger, ctx context.Context) { l.Info(ctx, "fine") },
			wantMsg:  "fine",
		},
		{
			name:     "Warn does not report",
			withMock: true,
			log:      func(l *Logger, ctx context.Context) { l.Warn(ctx, "careful") },
			wantMsg:  "careful",
		},
		{
			name:    "Error without a reporter still logs and does not panic",
			log:     func(l *Logger, ctx context.Context) { l.Error(ctx, "no reporter", boom) },
			wantMsg: "no reporter",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buf := &obsSyncBuffer{}
			l := NewLoggerTo(buf, zapcore.InfoLevel)
			ctx := context.WithValue(context.Background(), obsCtxKey{}, "marker")

			var bufAtReport string
			if tt.withMock {
				rep := mocks.NewMockErrorReporter(gomock.NewController(t))
				if tt.wantReport {
					rep.EXPECT().
						Report(ctx, tt.wantMsg, boom).
						Do(func(context.Context, string, error) { bufAtReport = buf.String() }).
						Times(1)
				}
				l.SetErrorReporter(rep)
			}

			tt.log(l, ctx)

			require.Contains(t, buf.String(), tt.wantMsg)
			if tt.wantReport {
				assert.Contains(t, bufAtReport, tt.wantMsg, "Report ran before the line was written")
			}
		})
	}
}

func spareCapacityParent(t *testing.T) (context.Context, []Field) {
	t.Helper()
	// Seeded directly: a fixed WithFields allocates exact capacity, so it can no
	// longer produce the spare-capacity parent this regression needs.
	seeded := make([]Field, 0, 8)
	for _, k := range []string{"a", "b", "c"} {
		seeded = append(seeded, Field{Key: k, Value: k})
	}
	ctx := context.WithValue(context.Background(), observabilityKey, seeded)
	fields := getObservabilityFields(ctx)
	require.Len(t, fields, 3)
	require.Greater(t, cap(fields), len(fields), "parent must have spare capacity for this regression to bite")
	return ctx, append([]Field(nil), fields...)
}

func TestWithFields_DoesNotMutateParent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		children [][]Field
	}{
		{
			name:     "single child leaves parent fields unchanged",
			children: [][]Field{{{Key: "x", Value: 1}}},
		},
		{
			name: "sibling children do not overwrite each other or the parent",
			children: [][]Field{
				{{Key: "x", Value: 1}},
				{{Key: "y", Value: 2}},
				{{Key: "z", Value: 3}, {Key: "w", Value: 4}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent, want := spareCapacityParent(t)

			kids := make([]context.Context, 0, len(tt.children))
			for _, fs := range tt.children {
				kids = append(kids, WithFields(parent, fs...))
			}

			assert.Equal(t, want, getObservabilityFields(parent))
			for i, kid := range kids {
				assert.Equal(t, append(append([]Field(nil), want...), tt.children[i]...), getObservabilityFields(kid))
			}
		})
	}
}

func TestWithFields_ConcurrentDerivationIsIsolated(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		goroutines int
	}{
		{name: "8 goroutines derive from one parent", goroutines: 8},
		{name: "64 goroutines derive from one parent", goroutines: 64},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent, want := spareCapacityParent(t)

			got := make([][]Field, tt.goroutines)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < tt.goroutines; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					child := WithFields(parent, Field{Key: "own", Value: i})
					runtime.Gosched()
					got[i] = getObservabilityFields(child)
				}(i)
			}
			close(start)
			wg.Wait()

			for i, fields := range got {
				expected := append(append([]Field(nil), want...), Field{Key: "own", Value: i})
				assert.Equal(t, expected, fields, "child %d", i)
			}
			assert.Equal(t, want, getObservabilityFields(parent))
		})
	}
}
