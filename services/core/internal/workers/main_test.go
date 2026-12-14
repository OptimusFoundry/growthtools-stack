package workers

import (
	"context"
	"os"
	"testing"

	"meerkat/platform/observability"
)

// Without an SDK provider spans are non-recording and carry no valid trace id.
func TestMain(m *testing.M) {
	if _, err := observability.InitTracing(context.Background(), observability.Config{}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
