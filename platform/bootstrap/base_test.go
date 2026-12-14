package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/observability"
	"meerkat/platform/secrets"
)

func TestNewCipher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings Settings
		wantErr  error
	}{
		{name: "no secrets in production returns no cipher", settings: Settings{Env: "production", NoSecrets: true}},
		{name: "no key in production fails", settings: Settings{Env: "production"}, wantErr: secrets.ErrNotConfigured},
		{name: "no key in development returns no cipher", settings: Settings{Env: "development"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cipher, err := newCipher(context.Background(), tt.settings, observability.NewLogger())

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Nil(t, cipher)
		})
	}
}

func TestBase_Cleanup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		eventsErr error
		nilEvents bool
		wantOrder []string
	}{
		{name: "flushes product events after metrics", wantOrder: []string{"tracing", "metrics", "events"}},
		{name: "a failing events shutdown does not stop cleanup", eventsErr: errors.New("x"), wantOrder: []string{"tracing", "metrics", "events"}},
		{name: "a nil events shutdown is skipped", nilEvents: true, wantOrder: []string{"tracing", "metrics"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var order []string
			b := &Base{
				Logger: observability.NewLogger(),
				ShutdownTracing: func(context.Context) error {
					order = append(order, "tracing")
					return nil
				},
			}
			b.OnShutdown("metrics", func(context.Context) error {
				order = append(order, "metrics")
				return nil
			})
			if tt.nilEvents {
				b.OnShutdown("product events", nil)
			} else {
				b.OnShutdown("product events", func(context.Context) error {
					order = append(order, "events")
					return tt.eventsErr
				})
			}

			b.Cleanup()

			assert.Equal(t, tt.wantOrder, order)
		})
	}
}
