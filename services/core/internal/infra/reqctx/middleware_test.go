package reqctx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"meerkat/platform/observability"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Detach(), observability.Middleware(observability.NewLogger()), RequestID())
	r.GET("/probe", handler)
	return r
}

func TestDetach_HandlerContextSurvivesClientDisconnect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		cancelBefore bool
	}{
		{name: "client disconnects before the handler runs", cancelBefore: true},
		{name: "client stays connected", cancelBefore: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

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
			assert.Equal(t, http.StatusNoContent, w.Code)
		})
	}
}

func TestRequestID_HeaderReachesContext(t *testing.T) {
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
				gotID = GetRequestID(c.Request.Context())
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
