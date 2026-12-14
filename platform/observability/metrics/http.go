package metrics

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	HTTPRequests        = Def{Name: "lp_http_requests_total", Kind: Counter, Unit: "1", Question: "API", Labels: []string{"route", "method", "status"}}
	HTTPRequestDuration = Def{Name: "lp_http_request_duration_seconds", Kind: Histogram, Unit: "s", Question: "API", Labels: []string{"route", "method", "status"}}
)

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}

func HTTPMiddleware(r *Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/health" {
			c.Next()
			return
		}

		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		labels := []Label{
			NewLabel("route", route),
			NewLabel("method", methodLabel(c.Request.Method)),
			NewLabel("status", statusClass(c.Writer.Status())),
		}
		r.Add(HTTPRequests, 1, labels...)
		r.Record(HTTPRequestDuration, time.Since(start).Seconds(), labels...)
	}
}

func statusClass(code int) string {
	return fmt.Sprintf("%dxx", code/100)
}

// Bounds the method label so a client cannot grow the series count.
func methodLabel(m string) string {
	if httpMethods[m] {
		return m
	}
	return "other"
}
