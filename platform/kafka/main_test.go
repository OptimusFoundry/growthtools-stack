package kafka

import (
	"context"
	"os"
	"testing"

	"meerkat/platform/observability"
)

// Without an SDK provider spans are non-recording and reuse the parent span id,
// so span-id and root-span assertions cannot hold.
func TestMain(m *testing.M) {
	if _, err := observability.InitTracing(context.Background(), observability.Config{}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
