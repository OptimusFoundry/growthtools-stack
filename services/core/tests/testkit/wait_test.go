//go:build integration

package testkit_test

import (
	"context"
	"testing"
	"time"

	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitFor_returnsWhenConditionHolds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		trueOnPoll int
	}{
		{name: "returns nil after the condition holds on the third poll", trueOnPoll: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			polls := 0
			err := testkit.Poll(ctx, 5*time.Millisecond, func() bool {
				polls++
				return polls >= tt.trueOnPoll
			})

			require.NoError(t, err)
			assert.Equal(t, tt.trueOnPoll, polls)
		})
	}
}

func TestWaitFor_failsOnTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		timeout time.Duration
	}{
		{name: "returns the deadline error when the condition never holds", timeout: 300 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()

			err := testkit.Poll(ctx, 10*time.Millisecond, func() bool { return false })

			require.ErrorIs(t, err, context.DeadlineExceeded)
		})
	}
}
