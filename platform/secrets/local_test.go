package secrets_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/secrets"
)

func testKey() []byte { return bytes.Repeat([]byte{0x42}, 32) }

func TestLocalKeyAllowed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  string
		want bool
	}{
		{"allows the empty env", "", true},
		{"allows development", "development", true},
		{"allows dev", "dev", true},
		{"allows test", "test", true},
		{"rejects production", "production", false},
		{"rejects staging", "staging", false},
		{"rejects prod", "prod", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, secrets.LocalKeyAllowed(tt.env))
		})
	}
}

func TestNewLocal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		keyLen  int
		env     string
		wantErr error
	}{
		{"accepts a 32-byte key in the empty env", 32, "", nil},
		{"accepts a 32-byte key in development", 32, "development", nil},
		{"accepts a 32-byte key in dev", 32, "dev", nil},
		{"accepts a 32-byte key in test", 32, "test", nil},
		{"rejects production", 32, "production", secrets.ErrLocalKeyNotAllowed},
		{"rejects staging", 32, "staging", secrets.ErrLocalKeyNotAllowed},
		{"checks env before key length", 16, "production", secrets.ErrLocalKeyNotAllowed},
		{"rejects a 16-byte key", 16, "test", secrets.ErrInvalidKey},
		{"rejects a 31-byte key", 31, "test", secrets.ErrInvalidKey},
		{"rejects a 33-byte key", 33, "test", secrets.ErrInvalidKey},
		{"rejects a 0-byte key", 0, "test", secrets.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, err := secrets.NewLocal(bytes.Repeat([]byte{0x42}, tt.keyLen), tt.env)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, c)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, c)
		})
	}
}

func TestLocalCipher_RoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"round-trips a short secret", []byte("hunter2")},
		{"round-trips empty plaintext", []byte{}},
		{"round-trips 1 MiB", bytes.Repeat([]byte{0xAB}, 1<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			c, err := secrets.NewLocal(testKey(), "test")
			require.NoError(t, err)

			sealed, err := c.Encrypt(ctx, tt.plaintext)
			require.NoError(t, err)
			require.NotEmpty(t, sealed)
			assert.Equal(t, byte(0x01), sealed[0])
			assert.Len(t, sealed, 1+12+len(tt.plaintext)+16)

			got, err := c.Decrypt(ctx, sealed)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(tt.plaintext, got))
		})
	}
}

func TestLocalCipher_Encrypt_FreshNonce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		plaintext []byte
	}{
		{"two encrypts of the same plaintext differ", []byte("same input")},
		{"two encrypts of empty plaintext differ", []byte{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			c, err := secrets.NewLocal(testKey(), "test")
			require.NoError(t, err)

			a, err := c.Encrypt(ctx, tt.plaintext)
			require.NoError(t, err)
			b, err := c.Encrypt(ctx, tt.plaintext)
			require.NoError(t, err)
			assert.NotEqual(t, a, b)
		})
	}
}

func TestLocalCipher_Decrypt(t *testing.T) {
	t.Parallel()

	seal := func(t *testing.T, c *secrets.LocalCipher) []byte {
		t.Helper()
		sealed, err := c.Encrypt(context.Background(), []byte("secret value"))
		require.NoError(t, err)
		require.NotEmpty(t, sealed)
		return sealed
	}

	tests := []struct {
		name    string
		mutate  func(t *testing.T, c *secrets.LocalCipher) []byte
		wantErr error
	}{
		{
			name:    "returns ErrMalformed for nil input",
			mutate:  func(*testing.T, *secrets.LocalCipher) []byte { return nil },
			wantErr: secrets.ErrMalformed,
		},
		{
			name:    "returns ErrMalformed for empty input",
			mutate:  func(*testing.T, *secrets.LocalCipher) []byte { return []byte{} },
			wantErr: secrets.ErrMalformed,
		},
		{
			name:    "returns ErrMalformed for version byte only",
			mutate:  func(*testing.T, *secrets.LocalCipher) []byte { return []byte{0x01} },
			wantErr: secrets.ErrMalformed,
		},
		{
			name: "returns ErrMalformed one byte below the minimum length",
			mutate: func(*testing.T, *secrets.LocalCipher) []byte {
				return append([]byte{0x01}, make([]byte, 12+16-1)...)
			},
			wantErr: secrets.ErrMalformed,
		},
		{
			name: "returns ErrCipherMismatch when the version byte is 0x02",
			mutate: func(t *testing.T, c *secrets.LocalCipher) []byte {
				s := seal(t, c)
				s[0] = 0x02
				return s
			},
			wantErr: secrets.ErrCipherMismatch,
		},
		{
			name: "returns ErrDecrypt for a minimum-length blob that fails authentication",
			mutate: func(*testing.T, *secrets.LocalCipher) []byte {
				return append([]byte{0x01}, make([]byte, 12+16)...)
			},
			wantErr: secrets.ErrDecrypt,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, err := secrets.NewLocal(testKey(), "test")
			require.NoError(t, err)

			got, err := c.Decrypt(context.Background(), tt.mutate(t, c))
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, got)
		})
	}
}

func TestLocalCipher_Decrypt_TamperedByte(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		plain []byte
	}{
		{"any flipped byte after the version fails authentication", []byte("secret value")},
		{"any flipped byte fails authentication for empty plaintext", []byte{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			c, err := secrets.NewLocal(testKey(), "test")
			require.NoError(t, err)
			sealed, err := c.Encrypt(ctx, tt.plain)
			require.NoError(t, err)
			require.Greater(t, len(sealed), 1)

			for i := 1; i < len(sealed); i++ {
				tampered := bytes.Clone(sealed)
				tampered[i] ^= 0x01
				got, err := c.Decrypt(ctx, tampered)
				require.ErrorIs(t, err, secrets.ErrDecrypt, "byte %d", i)
				assert.Nil(t, got)
			}
		})
	}
}

func TestLocalCipher_Decrypt_WrongKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		wantErr error
	}{
		{"returns ErrDecrypt when sealed under a different key", secrets.ErrDecrypt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			a, err := secrets.NewLocal(testKey(), "test")
			require.NoError(t, err)
			b, err := secrets.NewLocal(bytes.Repeat([]byte{0x07}, 32), "test")
			require.NoError(t, err)

			sealed, err := a.Encrypt(ctx, []byte("secret value"))
			require.NoError(t, err)
			_, err = b.Decrypt(ctx, sealed)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
