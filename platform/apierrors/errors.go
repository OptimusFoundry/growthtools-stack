// Package apierrors maps domain failures to the JSON error responses sent to HTTP clients.
package apierrors

import (
	"net/http"
	"strconv"
	"time"

	"meerkat/platform/observability"

	"github.com/gin-gonic/gin"
)

var logger = observability.NewLogger()

// ErrorResponse is the JSON structure returned to API clients
type ErrorResponse struct {
	Error   string         `json:"error"`
	Code    string         `json:"code,omitempty"`
	Matches int            `json:"matches,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

// respond writes the error response and logs correlation info
func respond(c *gin.Context, statusCode int, code, message string) {
	ctx := c.Request.Context()
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "status_code", Value: statusCode},
		observability.Field{Key: "error_code", Value: code},
		observability.Field{Key: "error_message", Value: message},
	)
	logger.Info(ctx, "API error response")

	c.JSON(statusCode, ErrorResponse{
		Error: message,
		Code:  code,
	})
}

// NotFound sends a 404 response
func NotFound(c *gin.Context, message string) {
	respond(c, http.StatusNotFound, "NOT_FOUND", message)
}

// BadRequest sends a 400 response
func BadRequest(c *gin.Context, code, message string) {
	respond(c, http.StatusBadRequest, code, message)
}

// Unauthorized sends a 401 response
func Unauthorized(c *gin.Context, message string) {
	respond(c, http.StatusUnauthorized, "UNAUTHORIZED", message)
}

// UnauthorizedWithCode sends a 401 response with the caller's error code.
func UnauthorizedWithCode(c *gin.Context, code, message string) {
	respond(c, http.StatusUnauthorized, code, message)
}

// Forbidden sends a 403 response
func Forbidden(c *gin.Context, code, message string) {
	respond(c, http.StatusForbidden, code, message)
}

// ForbiddenWithErrors sends a 403 response carrying per-field errors.
func ForbiddenWithErrors(c *gin.Context, code, message string, errors any) {
	ctx := observability.WithFields(c.Request.Context(),
		observability.Field{Key: "status_code", Value: http.StatusForbidden},
		observability.Field{Key: "error_code", Value: code},
		observability.Field{Key: "error_message", Value: message},
	)
	logger.Info(ctx, "API error response")

	c.JSON(http.StatusForbidden, unprocessableResponse{Error: message, Code: code, Errors: errors})
}

// BadRequestWithErrors sends a 400 response carrying per-field errors.
func BadRequestWithErrors(c *gin.Context, code, message string, errors any) {
	ctx := observability.WithFields(c.Request.Context(),
		observability.Field{Key: "status_code", Value: http.StatusBadRequest},
		observability.Field{Key: "error_code", Value: code},
		observability.Field{Key: "error_message", Value: message},
	)
	logger.Info(ctx, "API error response")

	c.JSON(http.StatusBadRequest, unprocessableResponse{Error: message, Code: code, Errors: errors})
}

// Conflict sends a 409 response
func Conflict(c *gin.Context, code, message string) {
	respond(c, http.StatusConflict, code, message)
}

// ConflictWithMatches sends a 409 response carrying how many records matched.
func ConflictWithMatches(c *gin.Context, code, message string, matches int) {
	ctx := observability.WithFields(c.Request.Context(),
		observability.Field{Key: "status_code", Value: http.StatusConflict},
		observability.Field{Key: "error_code", Value: code},
		observability.Field{Key: "error_message", Value: message},
	)
	logger.Info(ctx, "API error response")

	c.JSON(http.StatusConflict, ErrorResponse{Error: message, Code: code, Matches: matches})
}

// PaymentRequired sends a 402 response.
func PaymentRequired(c *gin.Context, code, message string) {
	respond(c, http.StatusPaymentRequired, code, message)
}

// ServiceUnavailable sends a 503 response and logs the internal error
func ServiceUnavailable(c *gin.Context, code, message string, internalErr error) {
	ctx := c.Request.Context()
	logger.Error(ctx, "service unavailable", internalErr)
	respond(c, http.StatusServiceUnavailable, code, message)
}

// InternalError sends a sanitized 500 response - never exposes internal details
func InternalError(c *gin.Context, internalErr error) {
	ctx := c.Request.Context()
	logger.Error(ctx, "internal error", internalErr)
	respond(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred. Please try again later.")
}

type unprocessableResponse struct {
	Error  string `json:"error"`
	Code   string `json:"code"`
	Errors any    `json:"errors"`
}

// Unprocessable sends a 422 response carrying per-field errors.
func Unprocessable(c *gin.Context, code, message string, errors any) {
	ctx := observability.WithFields(c.Request.Context(),
		observability.Field{Key: "status_code", Value: http.StatusUnprocessableEntity},
		observability.Field{Key: "error_code", Value: code},
		observability.Field{Key: "error_message", Value: message},
	)
	logger.Info(ctx, "API error response")

	c.JSON(http.StatusUnprocessableEntity, unprocessableResponse{Error: message, Code: code, Errors: errors})
}

// PayloadTooLarge sends a 413 response
func PayloadTooLarge(c *gin.Context, code, message string) {
	respond(c, http.StatusRequestEntityTooLarge, code, message)
}

// TooManyRequests writes a 429 response.
func TooManyRequests(c *gin.Context, code, message string) {
	c.JSON(http.StatusTooManyRequests, ErrorResponse{Error: message, Code: code})
}

// Gone writes a 410 response.
func Gone(c *gin.Context, code, message string) {
	c.JSON(http.StatusGone, ErrorResponse{Error: message, Code: code})
}

// BadGateway sends a 502 response.
func BadGateway(c *gin.Context, code, message string) {
	respond(c, http.StatusBadGateway, code, message)
}

// GatewayTimeout sends a 504 response.
func GatewayTimeout(c *gin.Context, code, message string) {
	respond(c, http.StatusGatewayTimeout, code, message)
}

// InsufficientStorage sends a 507 response.
func InsufficientStorage(c *gin.Context, code, message string) {
	respond(c, http.StatusInsufficientStorage, code, message)
}

// RespondWithDetails sends an error response with an optional details object.
func RespondWithDetails(c *gin.Context, statusCode int, code, message string, details map[string]any) {
	if c.Request != nil {
		ctx := observability.WithFields(c.Request.Context(),
			observability.Field{Key: "status_code", Value: statusCode},
			observability.Field{Key: "error_code", Value: code},
			observability.Field{Key: "error_message", Value: message},
		)
		logger.Info(ctx, "API error response")
	}

	c.JSON(statusCode, ErrorResponse{Error: message, Code: code, Details: details})
}

// TooManyRequestsWithRetry sends a 429 response. A positive retryAfter sets
// Retry-After in whole seconds, rounded up.
func TooManyRequestsWithRetry(c *gin.Context, code, message string, retryAfter time.Duration, details map[string]any) {
	if retryAfter > 0 {
		secs := retryAfter / time.Second
		if retryAfter%time.Second != 0 {
			secs++
		}
		c.Header("Retry-After", strconv.FormatInt(int64(max(secs, 1)), 10))
	}

	RespondWithDetails(c, http.StatusTooManyRequests, code, message, details)
}
