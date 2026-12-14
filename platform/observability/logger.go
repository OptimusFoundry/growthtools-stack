// Package observability provides the structured logger, tracing, error reporting, and redaction shared by all layers.
package observability

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Field represents a key-value pair for observability.
type Field struct {
	Key   string
	Value interface{}
}

// MetricField represents a key-value pair for logging metrics.
type MetricField struct {
	Key   string
	Value interface{}
}

type ObservabilityContextKey string

const observabilityKey ObservabilityContextKey = "observability_fields"

// WithFields adds a set of observability fields to the context.
func WithFields(ctx context.Context, fields ...Field) context.Context {
	existingFields := getObservabilityFields(ctx)
	// Copy into a fresh slice: appending to the parent's slice can write into its
	// spare capacity, racing with concurrent WithFields calls on the same ctx.
	merged := make([]Field, 0, len(existingFields)+len(fields))
	merged = append(merged, existingFields...)
	merged = append(merged, fields...)
	return context.WithValue(ctx, observabilityKey, merged)
}

// Get observability fields from context.
func getObservabilityFields(ctx context.Context) []Field {
	if fields, ok := ctx.Value(observabilityKey).([]Field); ok {
		return fields
	}
	return nil
}

// mergeFields lets explicit metric fields override ctx fields of the same key.
func mergeFields(ctx context.Context, fields []MetricField) []zapcore.Field {
	merged := make([]Field, 0, len(fields))
	index := make(map[string]int)
	add := func(f Field) {
		if i, ok := index[f.Key]; ok {
			merged[i] = f
			return
		}
		index[f.Key] = len(merged)
		merged = append(merged, f)
	}
	for _, f := range getObservabilityFields(ctx) {
		add(f)
	}
	for _, f := range fields {
		add(Field{Key: f.Key, Value: f.Value})
	}
	return redactFields(merged)
}

func redactFields(fields []Field) []zapcore.Field {
	out := make([]zapcore.Field, 0, len(fields))
	for _, f := range fields {
		if zf, ok := redactedField(f.Key, f.Value); ok {
			out = append(out, zf)
		}
	}
	return out
}

// GetRealClientIP extracts the real client IP from CloudFront headers.
// CloudFront-Viewer-Address contains the client IP in "IP:port" format.
// Falls back to c.ClientIP() if the header is not present.
func GetRealClientIP(c *gin.Context) string {
	if viewerAddr := c.GetHeader("CloudFront-Viewer-Address"); viewerAddr != "" {
		// Extract IP from "IP:port" format
		if colonIdx := strings.LastIndex(viewerAddr, ":"); colonIdx > 0 {
			return viewerAddr[:colonIdx]
		}
		return viewerAddr
	}
	return c.ClientIP()
}

// GetRealUserAgent extracts the user agent.
// CloudFront forwards the original User-Agent header, so we use the standard method.
func GetRealUserAgent(c *gin.Context) string {
	return c.Request.UserAgent()
}

// CloudFrontViewerInfo contains all CloudFront viewer headers
type CloudFrontViewerInfo struct {
	// Geographic data
	Country      *string
	Region       *string
	RegionCode   *string
	City         *string
	PostalCode   *string
	UserTimezone *string
	Latitude     *float64
	Longitude    *float64
	MetroCode    *string

	// Device detection (enum values)
	DeviceType *string // desktop, mobile, tablet, smarttv, unknown
	DeviceOS   *string // android, ios, other
}

// strPtrIfNotEmpty returns a pointer to the string if non-empty, otherwise nil
func strPtrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetCloudFrontViewerInfo extracts all CloudFront viewer headers from the request.
func GetCloudFrontViewerInfo(c *gin.Context) CloudFrontViewerInfo {
	info := CloudFrontViewerInfo{
		// Geographic data
		Country:      strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Country-Name")),
		Region:       strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Country-Region-Name")),
		RegionCode:   strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Country-Region")),
		City:         strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-City")),
		PostalCode:   strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Postal-Code")),
		UserTimezone: strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Time-Zone")),
		MetroCode:    strPtrIfNotEmpty(c.GetHeader("CloudFront-Viewer-Metro-Code")),
	}

	// Parse latitude
	if lat := c.GetHeader("CloudFront-Viewer-Latitude"); lat != "" {
		if parsed, err := strconv.ParseFloat(lat, 64); err == nil {
			info.Latitude = &parsed
		}
	}

	// Parse longitude
	if lon := c.GetHeader("CloudFront-Viewer-Longitude"); lon != "" {
		if parsed, err := strconv.ParseFloat(lon, 64); err == nil {
			info.Longitude = &parsed
		}
	}

	// Device type
	deviceType := GetDeviceType(c)
	info.DeviceType = &deviceType

	// Device OS
	deviceOS := GetDeviceOS(c)
	info.DeviceOS = &deviceOS

	return info
}

// GetDeviceType determines the device type from CloudFront headers and User-Agent parsing.
// Uses CloudFront-Is-Mobile-Viewer header when available, falls back to User-Agent parsing.
// Returns "desktop", "mobile", "tablet", "smarttv", or "unknown".
func GetDeviceType(c *gin.Context) string {
	// CloudFront mobile header is still available
	if c.GetHeader("CloudFront-Is-Mobile-Viewer") == "true" {
		return "mobile"
	}

	// Parse User-Agent for tablet, smarttv, and desktop detection
	ua := strings.ToLower(c.Request.UserAgent())

	// Check for tablets (must check before mobile patterns since tablets often contain "mobile")
	if strings.Contains(ua, "ipad") ||
		(strings.Contains(ua, "android") && !strings.Contains(ua, "mobile")) ||
		strings.Contains(ua, "tablet") {
		return "tablet"
	}

	// Check for smart TVs
	if strings.Contains(ua, "smart-tv") ||
		strings.Contains(ua, "smarttv") ||
		strings.Contains(ua, "googletv") ||
		strings.Contains(ua, "appletv") ||
		strings.Contains(ua, "roku") ||
		strings.Contains(ua, "webos") ||
		strings.Contains(ua, "tizen") {
		return "smarttv"
	}

	// Check for mobile (fallback if CloudFront header wasn't present)
	if strings.Contains(ua, "mobile") ||
		strings.Contains(ua, "iphone") ||
		strings.Contains(ua, "ipod") ||
		(strings.Contains(ua, "android") && strings.Contains(ua, "mobile")) {
		return "mobile"
	}

	// If we have a valid User-Agent, assume desktop
	if ua != "" {
		return "desktop"
	}

	return "unknown"
}

// GetDeviceOS determines the device OS from User-Agent parsing.
// Returns "android", "ios", or "other".
func GetDeviceOS(c *gin.Context) string {
	ua := strings.ToLower(c.Request.UserAgent())

	if strings.Contains(ua, "android") {
		return "android"
	}
	if strings.Contains(ua, "iphone") ||
		strings.Contains(ua, "ipad") ||
		strings.Contains(ua, "ipod") ||
		strings.Contains(ua, "ios") {
		return "ios"
	}
	return "other"
}

// Middleware starts the server span, adds observability fields and logs each request.
func Middleware(l *Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		isHealth := c.Request.URL.Path == "/health"
		path := maskPath(redactPath(c))

		var span trace.Span
		if !isHealth {
			ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(c.Request.Header))
			name := c.FullPath()
			if name == "" {
				name = path
			}
			ctx, span = tracer().Start(ctx, c.Request.Method+" "+name, trace.WithSpanKind(trace.SpanKindServer))
			c.Writer.Header().Set("X-Trace-ID", TraceIDFromContext(ctx))
		}

		requestID := c.Request.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = fmt.Sprintf("req-%s", uuid.New().String())
			c.Request.Header.Set("X-Request-ID", requestID)
		}
		c.Writer.Header().Set("X-Request-ID", requestID)

		ctx = WithFields(ctx,
			Field{"request_id", requestID},
			Field{"path", path},
			Field{"method", c.Request.Method},
			Field{"client_ip", GetRealClientIP(c)},
			Field{"user_agent", GetRealUserAgent(c)},
		)

		if c.Request.ContentLength > 0 {
			ctx = WithFields(ctx, Field{"content_length", c.Request.ContentLength})
		}

		if len(c.Request.URL.RawQuery) > 0 {
			ctx = WithFields(ctx, Field{"query_params", redactQuery(c.Request.URL.RawQuery)})
		}

		c.Request = c.Request.WithContext(ctx)

		start := time.Now()
		defer func() {
			panicked := false
			if r := recover(); r != nil {
				panicked = true
				l.Error(c.Request.Context(), "Recovered from panic", PanicError{Where: "http handler", Type: fmt.Sprintf("%T", r)})
				c.AbortWithStatus(500)
			}

			if isHealth {
				return
			}
			status := c.Writer.Status()
			defer func() {
				span.SetAttributes(
					attribute.String("http.request.method", c.Request.Method),
					attribute.String("http.route", c.FullPath()),
					attribute.Int("http.response.status_code", status),
				)
				if panicked || status >= 500 {
					span.SetStatus(codes.Error, "")
				}
				span.End()
			}()

			latency := time.Since(start)
			ctx = WithFields(ctx, Field{"latency_ns", latency.Nanoseconds()})
			l.Info(ctx, "Request processed")

			l.Metrics(c.Request.Context(),
				MetricField{"method", c.Request.Method},
				MetricField{"path", path},
				MetricField{"status", status},
				MetricField{"latency", latency},
				MetricField{"request_id", c.Request.Header.Get("X-Request-ID")},
			)
		}()
		c.Next()
	}
}

// maskPath hides the receive URL token, which is the last segment of /hooks/<project>/<name>/<token>.
func maskPath(p string) string {
	segments := strings.Split(p, "/")
	if len(segments) >= 5 && segments[0] == "" && segments[1] == "hooks" {
		return "/hooks/" + segments[2] + "/" + segments[3] + "/****"
	}
	return p
}

// redactPath masks the secret :token path segment so it never reaches logs or metrics.
func redactPath(c *gin.Context) string {
	path := c.Request.URL.Path
	token := c.Param("token")
	if token == "" {
		return path
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		if seg == token {
			segments[i] = "[REDACTED]"
		}
	}
	return strings.Join(segments, "/")
}

var sensitiveQueryParams = map[string]struct{}{
	"code": {}, "state": {}, "access_token": {}, "refresh_token": {}, "token": {},
}

// redactQuery masks OAuth callback credentials, which would otherwise land in logs verbatim.
func redactQuery(raw string) string {
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		name, _, hasValue := strings.Cut(part, "=")
		if !hasValue {
			continue
		}
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		if _, ok := sensitiveQueryParams[strings.ToLower(name)]; ok {
			parts[i] = part[:strings.Index(part, "=")+1] + "[REDACTED]"
		}
	}
	return strings.Join(parts, "&")
}

type Logger struct {
	zapLogger *zap.Logger
	reporter  atomic.Pointer[ErrorReporter]
}

func zapOptions() []zap.Option {
	return []zap.Option{
		zap.AddCaller(),
		zap.AddCallerSkip(1),
		zap.AddStacktrace(zapcore.ErrorLevel),
	}
}

func NewLogger() *Logger {
	zapLogger, _ := zap.NewProduction()
	return &Logger{zapLogger: zapLogger.WithOptions(zapOptions()...)}
}

const (
	KeyTraceID        = "trace_id"
	KeySpanID         = "span_id"
	KeyXRayTraceID    = "xray_trace_id"
	KeyAccountID      = "account_id"
	KeyProjectID      = "project_id"
	KeyRunID          = "run_id"
	KeyTurnID         = "turn_id"
	KeyEventID        = "event_id"
	KeyRuleInstanceID = "rule_instance_id"
	KeyConnectionID   = "connection_id"
	KeyActionID       = "action_id"
)

// NewLoggerTo writes JSON lines to w; used where output must be captured (tests).
func NewLoggerTo(w io.Writer, level zapcore.Level) *Logger {
	core := zapcore.NewCore(
		zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(w),
		level,
	)
	return &Logger{zapLogger: zap.New(core, zapOptions()...)}
}

// xrayTraceID renders the id in X-Ray's 1-<8 hex epoch>-<24 hex random> form.
func xrayTraceID(id trace.TraceID) string {
	s := id.String()
	return "1-" + s[:8] + "-" + s[8:]
}

func (l *Logger) SetErrorReporter(r ErrorReporter) {
	l.reporter.Store(&r)
}

func (l *Logger) report(ctx context.Context, msg string, err error) {
	if r := l.reporter.Load(); r != nil {
		(*r).Report(ctx, msg, err)
	}
}

func (l *Logger) flush(timeout time.Duration) {
	if r := l.reporter.Load(); r != nil {
		(*r).Flush(timeout)
	}
}

// loggerFromContext attaches ctx fields; redaction applies from Info up, Debug passes through.
func (l *Logger) loggerFromContext(ctx context.Context, level zapcore.Level) *zap.Logger {
	sc := trace.SpanContextFromContext(ctx)
	fields := getObservabilityFields(ctx)
	zapFields := make([]zapcore.Field, 0, len(fields)+2)

	if sc.IsValid() {
		zapFields = append(zapFields,
			zap.String(KeyTraceID, sc.TraceID().String()),
			zap.String(KeySpanID, sc.SpanID().String()),
			zap.String(KeyXRayTraceID, xrayTraceID(sc.TraceID())),
		)
	}

	kept := make([]Field, 0, len(fields))
	for _, f := range fields {
		if sc.IsValid() && (f.Key == KeyTraceID || f.Key == KeySpanID || f.Key == KeyXRayTraceID) {
			continue
		}
		kept = append(kept, f)
	}

	if level >= zapcore.InfoLevel {
		zapFields = append(zapFields, redactFields(kept)...)
	} else {
		for _, f := range kept {
			zapFields = append(zapFields, zap.Any(f.Key, f.Value))
		}
	}

	return l.zapLogger.With(zapFields...)
}

func (l *Logger) Info(ctx context.Context, msg string) {
	l.loggerFromContext(ctx, zapcore.InfoLevel).Info(msg)
}

func (l *Logger) InfoWithError(ctx context.Context, msg string, err error) {
	l.loggerFromContext(ctx, zapcore.InfoLevel).Info(msg, zap.Error(err))
}

// Error writes the line first, then hands the error to the reporter.
func (l *Logger) Error(ctx context.Context, msg string, err error) {
	l.loggerFromContext(ctx, zapcore.ErrorLevel).Error(msg, zap.Error(err))
	l.report(ctx, msg, err)
}

func (l *Logger) Warn(ctx context.Context, msg string) {
	l.loggerFromContext(ctx, zapcore.WarnLevel).Warn(msg)
}

func (l *Logger) Debug(ctx context.Context, msg string) {
	l.loggerFromContext(ctx, zapcore.DebugLevel).Debug(msg)
}

// Fatal reports and flushes before zap's Fatal, which exits the process.
func (l *Logger) Fatal(ctx context.Context, msg string, err error) {
	l.report(ctx, msg, err)
	l.flush(2 * time.Second)
	l.loggerFromContext(ctx, zapcore.FatalLevel).Fatal(msg, zap.Error(err))
}

func (l *Logger) Metrics(ctx context.Context, fields ...MetricField) {
	merged := mergeFields(ctx, fields)
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		merged = append(merged,
			zap.String(KeyTraceID, sc.TraceID().String()),
			zap.String(KeySpanID, sc.SpanID().String()),
			zap.String(KeyXRayTraceID, xrayTraceID(sc.TraceID())),
		)
	}
	l.zapLogger.Info("Metrics", merged...)
}
