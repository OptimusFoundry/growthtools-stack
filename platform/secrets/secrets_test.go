package secrets_test

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/secrets"
)

func TestNew(t *testing.T) {
	t.Parallel()

	validLocal := base64.StdEncoding.EncodeToString(testKey())

	tests := []struct {
		name     string
		cfg      secrets.Config
		env      string
		wantErr  error
		wantType any
	}{
		{
			name:     "returns a KMS cipher when a KMS key id is set",
			cfg:      secrets.Config{KMSKeyID: testKeyID, AWSRegion: "us-east-1"},
			env:      "production",
			wantType: &secrets.KMSCipher{},
		},
		{
			name:     "returns a local cipher when only a local key is set",
			cfg:      secrets.Config{LocalKey: validLocal},
			env:      "test",
			wantType: &secrets.LocalCipher{},
		},
		{
			name:     "prefers KMS over a local key",
			cfg:      secrets.Config{KMSKeyID: testKeyID, AWSRegion: "us-east-1", LocalKey: validLocal},
			env:      "test",
			wantType: &secrets.KMSCipher{},
		},
		{
			name:    "returns ErrNotConfigured when neither key is set",
			cfg:     secrets.Config{},
			env:     "test",
			wantErr: secrets.ErrNotConfigured,
		},
		{
			name:    "returns ErrInvalidKey for a non-base64 local key",
			cfg:     secrets.Config{LocalKey: "!!!not-base64!!!"},
			env:     "test",
			wantErr: secrets.ErrInvalidKey,
		},
		{
			name:    "returns ErrInvalidKey for a base64 local key of the wrong length",
			cfg:     secrets.Config{LocalKey: base64.StdEncoding.EncodeToString([]byte("short"))},
			env:     "test",
			wantErr: secrets.ErrInvalidKey,
		},
		{
			name:    "returns ErrLocalKeyNotAllowed for a local key in production",
			cfg:     secrets.Config{LocalKey: validLocal},
			env:     "production",
			wantErr: secrets.ErrLocalKeyNotAllowed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, err := secrets.New(context.Background(), tt.cfg, tt.env)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, c)
				return
			}
			require.NoError(t, err)
			assert.IsType(t, tt.wantType, c)
		})
	}
}
