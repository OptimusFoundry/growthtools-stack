package apierrors

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ginInitOnce sync.Once

func newTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	ginInitOnce.Do(func() { gin.SetMode(gin.TestMode) })
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	return c, w
}

type fieldError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func TestUnprocessable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		code       string
		message    string
		errors     any
		wantErrors []fieldError
	}{
		{
			name:       "writes 422 with the field errors",
			code:       "UNPROCESSABLE",
			message:    "project spec invalid",
			errors:     []fieldError{{Path: "triggers[0].start.on", Message: "unknown webhook"}, {Path: "name", Message: "required"}},
			wantErrors: []fieldError{{Path: "triggers[0].start.on", Message: "unknown webhook"}, {Path: "name", Message: "required"}},
		},
		{
			name:       "a single field error",
			code:       "UNPROCESSABLE",
			message:    "project spec invalid",
			errors:     []fieldError{{Path: "", Message: "expected a mapping"}},
			wantErrors: []fieldError{{Path: "", Message: "expected a mapping"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			Unprocessable(c, tt.code, tt.message, tt.errors)

			assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
			var body struct {
				Error  string       `json:"error"`
				Code   string       `json:"code"`
				Errors []fieldError `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
			assert.Equal(t, tt.wantErrors, body.Errors)
		})
	}
}

func TestForbiddenWithErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		code       string
		message    string
		errors     any
		wantErrors []fieldError
	}{
		{
			name:       "writes 403 with the errors array",
			code:       "TOOL_REFUSED",
			message:    "the tool refused the call",
			errors:     []fieldError{{Path: "tool", Message: "role_required"}},
			wantErrors: []fieldError{{Path: "tool", Message: "role_required"}},
		},
		{
			name:       "passes several errors through in order",
			code:       "TOOL_REFUSED",
			message:    "refused",
			errors:     []fieldError{{Path: "tool", Message: "not_listed"}, {Path: "input", Message: "bad"}},
			wantErrors: []fieldError{{Path: "tool", Message: "not_listed"}, {Path: "input", Message: "bad"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			ForbiddenWithErrors(c, tt.code, tt.message, tt.errors)

			assert.Equal(t, http.StatusForbidden, w.Code)
			var body struct {
				Error  string       `json:"error"`
				Code   string       `json:"code"`
				Errors []fieldError `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
			assert.Equal(t, tt.wantErrors, body.Errors)
		})
	}
}

func TestBadRequestWithErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		code       string
		message    string
		errors     any
		wantErrors []fieldError
	}{
		{
			name:       "writes 400 with the errors array",
			code:       "INVALID_REQUEST",
			message:    "the request is invalid",
			errors:     []fieldError{{Path: "channel", Message: "unknown"}},
			wantErrors: []fieldError{{Path: "channel", Message: "unknown"}},
		},
		{
			name:       "passes several errors through in order",
			code:       "INVALID_REQUEST",
			message:    "invalid",
			errors:     []fieldError{{Path: "channel", Message: "unknown"}, {Path: "text", Message: "required"}},
			wantErrors: []fieldError{{Path: "channel", Message: "unknown"}, {Path: "text", Message: "required"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			BadRequestWithErrors(c, tt.code, tt.message, tt.errors)

			assert.Equal(t, http.StatusBadRequest, w.Code)
			var body struct {
				Error  string       `json:"error"`
				Code   string       `json:"code"`
				Errors []fieldError `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
			assert.Equal(t, tt.wantErrors, body.Errors)
		})
	}
}

func TestUnauthorizedWithCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		code    string
		message string
	}{
		{name: "writes 401 with the given code and message", code: "INVALID_SESSION", message: "invalid or expired session"},
		{name: "passes a different code through untouched", code: "TOKEN_EXPIRED", message: "token expired"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			UnauthorizedWithCode(c, tt.code, tt.message)

			assert.Equal(t, http.StatusUnauthorized, w.Code)
			var body ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
		})
	}
}

func TestConflictWithMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		call           func(c *gin.Context)
		wantCode       string
		wantError      string
		wantMatches    int
		wantHasMatches bool
	}{
		{
			name:           "writes 409 with code, error, and matches count",
			call:           func(c *gin.Context) { ConflictWithMatches(c, "AMBIGUOUS", "many", 3) },
			wantCode:       "AMBIGUOUS",
			wantError:      "many",
			wantMatches:    3,
			wantHasMatches: true,
		},
		{
			name:        "plain Conflict omits matches field from JSON",
			call:        func(c *gin.Context) { Conflict(c, "CONFLICT", "already exists") },
			wantCode:    "CONFLICT",
			wantError:   "already exists",
			wantMatches: 0,
		},
		{
			name:        "omits matches when count is zero",
			call:        func(c *gin.Context) { ConflictWithMatches(c, "AMBIGUOUS", "no matches", 0) },
			wantCode:    "AMBIGUOUS",
			wantError:   "no matches",
			wantMatches: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			tt.call(c)

			assert.Equal(t, http.StatusConflict, w.Code)
			var body ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.wantError, body.Error)
			assert.Equal(t, tt.wantCode, body.Code)
			assert.Equal(t, tt.wantMatches, body.Matches)

			var payload map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
			if tt.wantHasMatches {
				assert.Equal(t, float64(tt.wantMatches), payload["matches"])
			} else {
				assert.NotContains(t, payload, "matches")
			}
		})
	}
}

func TestGatewayAndStorageErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		call       func(c *gin.Context, code, message string)
		code       string
		message    string
		wantStatus int
	}{
		{name: "BadGateway writes 502 with code and error", call: BadGateway, code: "UPSTREAM_ERROR", message: "compute gateway returned an invalid response", wantStatus: http.StatusBadGateway},
		{name: "GatewayTimeout writes 504 with code and error", call: GatewayTimeout, code: "UPSTREAM_TIMEOUT", message: "compute operation timed out", wantStatus: http.StatusGatewayTimeout},
		{name: "InsufficientStorage writes 507 with code and error", call: InsufficientStorage, code: "INSUFFICIENT_STORAGE", message: "workspace disk quota exceeded", wantStatus: http.StatusInsufficientStorage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			tt.call(c, tt.code, tt.message)

			assert.Equal(t, tt.wantStatus, w.Code)
			var body ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
			assert.Zero(t, body.Matches)
		})
	}
}

func TestRespondWithDetails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		statusCode     int
		details        map[string]any
		wantHasDetails bool
		wantDetails    map[string]any
	}{
		{
			name:           "writes 409 with populated details",
			statusCode:     http.StatusConflict,
			details:        map[string]any{"resource_id": "abc-123", "retryable": false},
			wantHasDetails: true,
			wantDetails:    map[string]any{"resource_id": "abc-123", "retryable": false},
		},
		{name: "writes 400 and omits details when nil", statusCode: http.StatusBadRequest, details: nil},
		{name: "writes 400 and omits details when empty", statusCode: http.StatusBadRequest, details: map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			RespondWithDetails(c, tt.statusCode, "SOME_CODE", "some message", tt.details)

			assert.Equal(t, tt.statusCode, w.Code)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &fields))
			_, hasDetails := fields["details"]
			assert.Equal(t, tt.wantHasDetails, hasDetails)

			var body ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, "some message", body.Error)
			assert.Equal(t, "SOME_CODE", body.Code)
			assert.Equal(t, tt.wantDetails, body.Details)
		})
	}
}

func TestTooManyRequestsWithRetry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		retryAfter     time.Duration
		details        map[string]any
		wantRetryAfter string
		wantHasDetails bool
	}{
		{name: "sets Retry-After to 1 for sub-second duration", retryAfter: 250 * time.Millisecond, details: map[string]any{"limit": float64(60)}, wantRetryAfter: "1", wantHasDetails: true},
		{name: "rounds a fractional duration up to whole seconds", retryAfter: 14*time.Second + 100*time.Millisecond, details: map[string]any{"scope": "account"}, wantRetryAfter: "15", wantHasDetails: true},
		{name: "sets exact seconds for a whole duration", retryAfter: 15 * time.Second, wantRetryAfter: "15"},
		{name: "leaves Retry-After empty when duration is zero", retryAfter: 0, wantRetryAfter: ""},
		{name: "leaves Retry-After empty when duration is negative", retryAfter: -2 * time.Second, wantRetryAfter: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			TooManyRequestsWithRetry(c, "RATE_LIMITED", "too many requests", tt.retryAfter, tt.details)

			assert.Equal(t, http.StatusTooManyRequests, w.Code)
			assert.Equal(t, tt.wantRetryAfter, w.Header().Get("Retry-After"))
			var fields map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &fields))
			_, hasDetails := fields["details"]
			assert.Equal(t, tt.wantHasDetails, hasDetails)
			assert.Equal(t, "RATE_LIMITED", fields["code"])
		})
	}
}

func TestPayloadTooLarge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		code    string
		message string
	}{
		{name: "writes 413 with the given code and message", code: "PAYLOAD_TOO_LARGE", message: "Request body exceeds 1 MiB"},
		{name: "passes a different code through untouched", code: "MESSAGE_TOO_LARGE", message: "Event too large to enqueue"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, w := newTestContext()

			PayloadTooLarge(c, tt.code, tt.message)

			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
			var body ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.message, body.Error)
			assert.Equal(t, tt.code, body.Code)
		})
	}
}
