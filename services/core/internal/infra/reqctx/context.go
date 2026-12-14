// Package reqctx holds the request-scoped values that core keeps in the context: the request ID,
// the authenticated user and the impersonation state.
package reqctx

import "context"

// requestIDCtxKey and userIDCtxKey are unexported so callers must use the typed
// helpers below, preventing key collisions from other packages.
type requestIDCtxKey struct{}
type userIDCtxKey struct{}
type isImpersonatedCtxKey struct{}
type impersonatedByCtxKey struct{}

// SetRequestID stores a request-ID in ctx, returning the new context.
// Called by RequestID after the platform middleware generated or read X-Request-ID.
func SetRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDCtxKey{}, id)
}

// GetRequestID returns the request-ID stored by SetRequestID, or "" if absent.
func GetRequestID(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return id
	}
	return ""
}

// SetUserID stores an authenticated user-ID (UUID string) in ctx, returning the new context.
// Called by auth.HandleJWTMiddleware after validating the JWT.
func SetUserID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, userIDCtxKey{}, id)
}

// GetUserID returns the user-ID stored by SetUserID, or "" if absent (unauthenticated).
func GetUserID(ctx context.Context) string {
	if id, ok := ctx.Value(userIDCtxKey{}).(string); ok {
		return id
	}
	return ""
}

// SetImpersonated marks the context as an impersonated session and records
// the real admin user ID (UUID string) performing the impersonation.
func SetImpersonated(ctx context.Context, adminUserID string) context.Context {
	ctx = context.WithValue(ctx, isImpersonatedCtxKey{}, true)
	ctx = context.WithValue(ctx, impersonatedByCtxKey{}, adminUserID)
	return ctx
}

// IsImpersonated returns true when the request is running under an active
// impersonation session (i.e. the impersonate cookie was valid).
func IsImpersonated(ctx context.Context) bool {
	v, _ := ctx.Value(isImpersonatedCtxKey{}).(bool)
	return v
}

// ImpersonatedBy returns the real admin user ID and true when the request is
// running under an active impersonation session. Returns "", false otherwise.
func ImpersonatedBy(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(impersonatedByCtxKey{}).(string)
	return id, ok && id != ""
}
