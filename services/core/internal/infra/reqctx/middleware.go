package reqctx

import (
	"context"

	"github.com/gin-gonic/gin"
)

// Detach keeps the request context alive after the client disconnects. Publishing and AI
// generation run inside a request and must finish when the browser tab closes. It must run
// before the platform observability middleware, which starts from the request context.
func Detach() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithoutCancel(c.Request.Context()))
		c.Next()
	}
}

// RequestID copies the X-Request-ID request header into the context, so the outbound HTTP
// client can send it on. It must run after the platform observability middleware, which sets
// the header when the client sent none.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Request.Header.Get("X-Request-ID")
		c.Request = c.Request.WithContext(SetRequestID(c.Request.Context(), id))
		c.Next()
	}
}
