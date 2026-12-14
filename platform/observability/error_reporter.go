package observability

//go:generate mockgen -source=error_reporter.go -destination=mocks/mock_error_reporter.go -package=mocks ErrorReporter

import (
	"context"
	"time"
)

type ErrorReporter interface {
	Report(ctx context.Context, msg string, err error)
	Flush(timeout time.Duration) bool
}
