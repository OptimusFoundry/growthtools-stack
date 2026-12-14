package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/servicetoken"
)

// t.Setenv forbids t.Parallel, so this test runs serially.
func TestLoadServiceToken(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		key     string
		want    servicetoken.Config
		wantErr error
	}{
		{name: "uses the set key in production", env: "production", key: "explicit-key", want: servicetoken.Config{Key: "explicit-key"}},
		{name: "the set key wins over the dev key in test", env: "test", key: "explicit-key", want: servicetoken.Config{Key: "explicit-key"}},
		{name: "falls back to the dev key in test", env: "test", want: servicetoken.Config{Key: devServiceTokenKey}},
		{name: "falls back to the dev key in development", env: "development", want: servicetoken.Config{Key: devServiceTokenKey}},
		{name: "falls back to the dev key when env is empty", env: "", want: servicetoken.Config{Key: devServiceTokenKey}},
		{name: "rejects an unset key in production", env: "production", wantErr: ErrServiceTokenKeyMissing},
		{name: "rejects an unset key in an unknown env", env: "staging", wantErr: ErrServiceTokenKeyMissing},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SERVICE_TOKEN_KEY", tt.key)

			got, err := LoadServiceToken(tt.env)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, servicetoken.Config{}, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
