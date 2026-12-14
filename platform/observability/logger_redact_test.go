package observability

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func TestRedactPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		target   string
		secret   string
		wantPath string
	}{
		{
			name:     "hook token segment is redacted",
			target:   "/hooks/whk_s3cretvalue",
			secret:   "whk_s3cretvalue",
			wantPath: "/hooks/[REDACTED]",
		},
		{
			name:     "invite token segment is redacted",
			target:   "/invites/inv_s3cretvalue/accept",
			secret:   "inv_s3cretvalue",
			wantPath: "/invites/[REDACTED]/accept",
		},
		{
			name:     "path without a token parameter is unchanged",
			target:   "/projects/abc123",
			wantPath: "/projects/abc123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			buf := &obsSyncBuffer{}
			var got string
			handler := func(c *gin.Context) {
				got = redactPath(c)
				c.Status(http.StatusOK)
			}
			r := gin.New()
			r.Use(Middleware(NewLoggerTo(buf, zapcore.InfoLevel)))
			r.POST("/hooks/:token", handler)
			r.POST("/invites/:token/accept", handler)
			r.GET("/projects/:id", handler)

			method := http.MethodPost
			if tt.secret == "" {
				method = http.MethodGet
			}
			req := httptest.NewRequest(method, tt.target, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)

			assert.Equal(t, tt.wantPath, got)
			line := obsFindLine(t, buf.String(), "Request processed")
			assert.Equal(t, tt.wantPath, line["path"])
			if tt.secret != "" {
				assert.NotContains(t, buf.String(), tt.secret)
			}
		})
	}
}

func TestMiddleware_QueryParamRedaction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		query       string
		secrets     []string
		wantVisible []string
	}{
		{
			name:        "redacts code and state on an oauth callback",
			query:       "code=sup3rsecretcode&state=sealedstatevalue&request=0b1f6a2e",
			secrets:     []string{"sup3rsecretcode", "sealedstatevalue"},
			wantVisible: []string{"request=0b1f6a2e"},
		},
		{
			name:        "redacts access_token refresh_token and token",
			query:       "access_token=ghu_aaa111&refresh_token=ghr_bbb222&token=tok_ccc333&tab=mine",
			secrets:     []string{"ghu_aaa111", "ghr_bbb222", "tok_ccc333"},
			wantVisible: []string{"tab=mine"},
		},
		{
			name:        "redacts a sensitive param that appears more than once",
			query:       "code=first_secret&code=second_secret&tab=mine",
			secrets:     []string{"first_secret", "second_secret"},
			wantVisible: []string{"tab=mine"},
		},
		{
			name:        "leaves non-sensitive params untouched",
			query:       "tab=mine&request=0b1f6a2e",
			wantVisible: []string{"tab=mine", "request=0b1f6a2e"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			buf := &obsSyncBuffer{}
			r := gin.New()
			r.Use(Middleware(NewLoggerTo(buf, zapcore.InfoLevel)))
			r.GET("/cb", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest(http.MethodGet, "/cb?"+tt.query, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)

			out := buf.String()
			for _, s := range tt.secrets {
				assert.NotContains(t, out, s)
			}
			line := obsFindLine(t, out, "Request processed")
			params, ok := line["query_params"].(string)
			require.True(t, ok, "query_params missing from %v", line)
			for _, v := range tt.wantVisible {
				assert.Contains(t, params, v)
			}
		})
	}
}

func TestMaskPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "hook url masks the token", path: "/hooks/p1/orders/tok-abc123", want: "/hooks/p1/orders/****"},
		{name: "hook url with extra segments masks once", path: "/hooks/p1/orders/tok-abc123/extra/more", want: "/hooks/p1/orders/****"},
		{name: "hook path without a token is unchanged", path: "/hooks/p/n", want: "/hooks/p/n"},
		{name: "bare hooks path is unchanged", path: "/hooks", want: "/hooks"},
		{name: "management hooks path is unchanged", path: "/api/protected/projects/x/hooks/n", want: "/api/protected/projects/x/hooks/n"},
		{name: "root is unchanged", path: "/", want: "/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, maskPath(tt.path))
		})
	}
}

func TestMiddleware_MasksHookToken(t *testing.T) {
	t.Parallel()

	const projectID = "0b1f6a2e-masks-hook-token"
	const maskedHookPath = "/hooks/" + projectID + "/orders/****"

	tests := []struct {
		name   string
		method string
		target string
		route  string
		check  func(t *testing.T, out string)
	}{
		{
			name:   "request log path masks the token",
			method: http.MethodPost,
			target: "/hooks/" + projectID + "/orders/tok-abc123",
			route:  "/hooks/:project_id/:name/:token",
			check: func(t *testing.T, out string) {
				assert.NotContains(t, out, "tok-abc123")
				line := obsFindLine(t, out, "Request processed")
				assert.Equal(t, maskedHookPath, line["path"])
			},
		},
		{
			name:   "metrics line masks the token",
			method: http.MethodPost,
			target: "/hooks/" + projectID + "/orders/tok-abc123",
			route:  "/hooks/:project_id/:name/:token",
			check: func(t *testing.T, out string) {
				line := obsFindLine(t, out, "Metrics")
				assert.Equal(t, maskedHookPath, line["path"])
			},
		},
		{
			name:   "handler log inherits the masked path",
			method: http.MethodPost,
			target: "/hooks/" + projectID + "/orders/tok-abc123",
			route:  "/hooks/:project_id/:name/:token",
			check: func(t *testing.T, out string) {
				line := obsFindLine(t, out, "x")
				assert.Equal(t, maskedHookPath, line["path"])
			},
		},
		{
			name:   "other paths are unchanged",
			method: http.MethodGet,
			target: "/cb",
			route:  "/cb",
			check: func(t *testing.T, out string) {
				line := obsFindLine(t, out, "Request processed")
				assert.Equal(t, "/cb", line["path"])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gin.SetMode(gin.TestMode)
			buf := &obsSyncBuffer{}
			l := NewLoggerTo(buf, zapcore.InfoLevel)
			r := gin.New()
			r.Use(Middleware(l))
			r.Handle(tt.method, tt.route, func(c *gin.Context) {
				l.Info(c.Request.Context(), "x")
				c.Status(http.StatusOK)
			})

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(tt.method, tt.target, nil))
			require.Equal(t, http.StatusOK, w.Code)

			tt.check(t, buf.String())
		})
	}

	t.Run("unrouted hook path span name is masked", func(t *testing.T) {
		t.Parallel()

		gin.SetMode(gin.TestMode)
		buf := &obsSyncBuffer{}
		r := gin.New()
		r.Use(Middleware(NewLoggerTo(buf, zapcore.InfoLevel)))

		target := "/hooks/" + projectID + "/orders/tok-zzz/extra"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target, nil))
		require.Equal(t, http.StatusNotFound, w.Code)

		want := "POST " + maskedHookPath
		found := false
		for _, s := range spanRecorder.Ended() {
			assert.NotContains(t, s.Name(), "tok-zzz")
			if s.Name() == want {
				found = true
			}
		}
		assert.True(t, found, "no ended span named %q", want)
	})
}
