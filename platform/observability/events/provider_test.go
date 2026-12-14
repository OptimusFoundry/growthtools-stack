package events

import (
	"context"
	"meerkat/platform/observability"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  observability.Config
	}{
		{"empty endpoint returns a dropping emitter", observability.Config{ServiceName: "meerkat-test"}},
		{
			"unreachable endpoint never blocks",
			observability.Config{ServiceName: "meerkat-test", OTLPEndpoint: "http://127.0.0.1:1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			type result struct {
				emitter  *Emitter
				shutdown func(context.Context) error
				err      error
			}
			done := make(chan result, 1)
			go func() {
				emitter, shutdown, err := New(tt.cfg)
				done <- result{emitter, shutdown, err}
			}()

			var created result
			select {
			case created = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("New blocked")
			}
			require.NoError(t, created.err)
			require.NotNil(t, created.emitter)
			require.NotNil(t, created.shutdown)

			emitted := make(chan struct{})
			go func() {
				defer close(emitted)
				for range 100 {
					created.emitter.Emit(context.Background(), SignIn, IDs{AccountID: uuid.New()}, String("method", "google"))
				}
			}()
			select {
			case <-emitted:
			case <-time.After(time.Second):
				t.Fatal("Emit blocked")
			}

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := created.shutdown(ctx)
			if tt.cfg.OTLPEndpoint == "" {
				assert.NoError(t, err)
			}
		})
	}
}
