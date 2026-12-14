//go:build integration

// The tests of this package do not call t.Parallel(). A publisher claims every
// unpublished row of the database, so a parallel test would lose its rows to a
// publisher that is down. The tests of broker_down_test.go and
// boot_without_broker_test.go must not run at the same time, and -p 1 keeps that.
package outage

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"meerkat/platform/kafka"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
)

func TestMain(m *testing.M) {
	env := testenv.Start(m)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	err := kafka.EnsureTopics(ctx, env.Cfg.Kafka.BrokerList(), topics.Specs())
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ensure topics: %v\n", err)
		env.Stop()
		os.Exit(1)
	}

	code := m.Run()
	env.Stop()
	os.Exit(code)
}
