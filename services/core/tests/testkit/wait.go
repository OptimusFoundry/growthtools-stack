//go:build integration

// Package testkit holds the waits, Kafka readers, seed helpers and the TCP
// forwarder that the integration-test packages share. It never imports testenv.
package testkit

import (
	"context"
	"testing"
	"time"
)

// AsyncWait is the longest wait for an asynchronous state.
const AsyncWait = 90 * time.Second

// Poll calls cond every interval until it is true or ctx ends.
// It returns nil when cond is true, and the context error otherwise.
func Poll(ctx context.Context, interval time.Duration, cond func() bool) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if cond() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// WaitFor polls cond every 100 ms for at most AsyncWait and fails the test
// with what when the wait ends.
func WaitFor(t testing.TB, cond func() bool, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), AsyncWait)
	defer cancel()
	if err := Poll(ctx, 100*time.Millisecond, cond); err != nil {
		t.Fatalf("testkit.WaitFor(%s): %v", what, err)
	}
}
