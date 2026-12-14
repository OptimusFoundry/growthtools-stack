package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTTPMiddleware(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		setup     func(r *gin.Engine)
		method    string
		path      string
		wantAttrs map[string]string
		wantNone  bool
	}{
		{
			name: "matched route records route method and 2xx",
			setup: func(r *gin.Engine) {
				r.GET("/items/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
			},
			method:    http.MethodGet,
			path:      "/items/42",
			wantAttrs: map[string]string{"route": "/items/:id", "method": "GET", "status": "2xx"},
		},
		{
			name: "handler 503 records 5xx",
			setup: func(r *gin.Engine) {
				r.GET("/fail", func(c *gin.Context) { c.Status(http.StatusServiceUnavailable) })
			},
			method:    http.MethodGet,
			path:      "/fail",
			wantAttrs: map[string]string{"route": "/fail", "method": "GET", "status": "5xx"},
		},
		{
			name: "redirect records 3xx",
			setup: func(r *gin.Engine) {
				r.POST("/go", func(c *gin.Context) { c.Redirect(http.StatusFound, "/x") })
			},
			method:    http.MethodPost,
			path:      "/go",
			wantAttrs: map[string]string{"route": "/go", "method": "POST", "status": "3xx"},
		},
		{
			name:      "unknown path records unmatched and 4xx",
			setup:     func(r *gin.Engine) {},
			method:    http.MethodGet,
			path:      "/nope",
			wantAttrs: map[string]string{"route": "unmatched", "method": "GET", "status": "4xx"},
		},
		{
			name: "unknown method records other",
			setup: func(r *gin.Engine) {
				r.Handle("PROPFIND", "/dav", func(c *gin.Context) { c.Status(http.StatusOK) })
			},
			method:    "PROPFIND",
			path:      "/dav",
			wantAttrs: map[string]string{"route": "/dav", "method": "other", "status": "2xx"},
		},
		{
			name: "health records nothing",
			setup: func(r *gin.Engine) {
				r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
			},
			method:   http.MethodGet,
			path:     "/health",
			wantNone: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			reg, collector := NewTest()
			router := gin.New()
			router.Use(HTTPMiddleware(reg))
			tt.setup(router)

			router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt.method, tt.path, nil))

			points := collector.Collect(t)
			if tt.wantNone {
				for _, p := range points {
					assert.NotEqual(t, HTTPRequests.Name, p.Name)
					assert.NotEqual(t, HTTPRequestDuration.Name, p.Name)
				}
				return
			}

			counter, ok := findPoint(points, HTTPRequests.Name)
			require.True(t, ok)
			assert.Equal(t, 1.0, counter.Value)
			assert.Equal(t, tt.wantAttrs, counter.Attrs)

			hist, ok := findPoint(points, HTTPRequestDuration.Name)
			require.True(t, ok)
			assert.Equal(t, uint64(1), hist.Count)
			assert.Equal(t, tt.wantAttrs, hist.Attrs)
		})
	}
}

func TestHTTPMiddleware_NilRegistry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "nil registry serves the request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(HTTPMiddleware(nil))
			router.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))

			assert.Equal(t, http.StatusOK, rec.Code)
		})
	}
}

func TestStatusClass(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code int
		want string
	}{
		{200, "2xx"}, {204, "2xx"}, {302, "3xx"}, {404, "4xx"}, {499, "4xx"}, {500, "5xx"}, {503, "5xx"},
	}

	for _, tt := range tests {
		t.Run(tt.want+" for "+http.StatusText(tt.code), func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, statusClass(tt.code))
		})
	}
}

func TestMethodLabel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		want   string
	}{
		{"GET is kept", "GET", "GET"},
		{"POST is kept", "POST", "POST"},
		{"PUT is kept", "PUT", "PUT"},
		{"PATCH is kept", "PATCH", "PATCH"},
		{"DELETE is kept", "DELETE", "DELETE"},
		{"HEAD is kept", "HEAD", "HEAD"},
		{"OPTIONS is kept", "OPTIONS", "OPTIONS"},
		{"PROPFIND becomes other", "PROPFIND", "other"},
		{"lower-case get becomes other", "get", "other"},
		{"empty becomes other", "", "other"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, methodLabel(tt.method))
		})
	}
}
