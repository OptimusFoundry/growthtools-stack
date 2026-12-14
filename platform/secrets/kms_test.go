package secrets_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"meerkat/platform/secrets"
	"meerkat/platform/secrets/mocks"
)

const testKeyID = "arn:aws:kms:us-east-1:111122223333:key/test"

var testEDK = []byte("encrypted-data-key-blob")

func dataKey() []byte { return bytes.Repeat([]byte{0x5A}, 32) }

func expectDataKey(m *mocks.MockKMSAPI, plaintext []byte) {
	m.EXPECT().
		GenerateDataKey(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ *kms.GenerateDataKeyInput, _ ...func(*kms.Options)) (*kms.GenerateDataKeyOutput, error) {
			return &kms.GenerateDataKeyOutput{
				Plaintext:      bytes.Clone(plaintext),
				CiphertextBlob: bytes.Clone(testEDK),
			}, nil
		})
}

func encryptWith(t *testing.T, c *secrets.KMSCipher) []byte {
	t.Helper()
	s, err := c.Encrypt(context.Background(), []byte("secret value"))
	require.NoError(t, err)
	require.Greater(t, len(s), 3+len(testEDK))
	return s
}

func TestNewKMS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		nilAPI  bool
		keyID   string
		wantErr error
	}{
		{"returns a cipher for a client and key id", false, testKeyID, nil},
		{"returns ErrNotConfigured for a nil client", true, testKeyID, secrets.ErrNotConfigured},
		{"returns ErrNotConfigured for an empty key id", false, "", secrets.ErrNotConfigured},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var api secrets.KMSAPI
			if !tt.nilAPI {
				api = mocks.NewMockKMSAPI(gomock.NewController(t))
			}
			c, err := secrets.NewKMS(api, tt.keyID)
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

func TestKMSCipher_RoundTrip(t *testing.T) {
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
			m := mocks.NewMockKMSAPI(gomock.NewController(t))

			m.EXPECT().
				GenerateDataKey(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, in *kms.GenerateDataKeyInput, _ ...func(*kms.Options)) (*kms.GenerateDataKeyOutput, error) {
					require.NotNil(t, in.KeyId)
					assert.Equal(t, testKeyID, *in.KeyId)
					assert.Equal(t, kmstypes.DataKeySpecAes256, in.KeySpec)
					return &kms.GenerateDataKeyOutput{
						Plaintext:      dataKey(),
						CiphertextBlob: bytes.Clone(testEDK),
					}, nil
				}).Times(1)
			m.EXPECT().
				Decrypt(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, in *kms.DecryptInput, _ ...func(*kms.Options)) (*kms.DecryptOutput, error) {
					assert.Equal(t, testEDK, in.CiphertextBlob)
					require.NotNil(t, in.KeyId)
					assert.Equal(t, testKeyID, *in.KeyId)
					return &kms.DecryptOutput{Plaintext: dataKey()}, nil
				}).Times(1)

			c, err := secrets.NewKMS(m, testKeyID)
			require.NoError(t, err)

			sealed, err := c.Encrypt(ctx, tt.plaintext)
			require.NoError(t, err)
			require.Greater(t, len(sealed), 3+len(testEDK))
			assert.Equal(t, byte(0x02), sealed[0])
			assert.Equal(t, uint16(len(testEDK)), binary.BigEndian.Uint16(sealed[1:3]))
			assert.Equal(t, testEDK, sealed[3:3+len(testEDK)])
			assert.Len(t, sealed, 3+len(testEDK)+12+len(tt.plaintext)+16)

			got, err := c.Decrypt(ctx, sealed)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(tt.plaintext, got))
		})
	}
}

func TestKMSCipher_Encrypt(t *testing.T) {
	t.Parallel()

	errKMS := errors.New("kms unavailable")

	tests := []struct {
		name    string
		setup   func(m *mocks.MockKMSAPI)
		wantErr error
	}{
		{
			name: "returns the wrapped KMS error when GenerateDataKey fails",
			setup: func(m *mocks.MockKMSAPI) {
				m.EXPECT().GenerateDataKey(gomock.Any(), gomock.Any()).Return(nil, errKMS)
			},
			wantErr: errKMS,
		},
		{
			name:    "returns ErrInvalidKey for a 16-byte data key",
			setup:   func(m *mocks.MockKMSAPI) { expectDataKey(m, make([]byte, 16)) },
			wantErr: secrets.ErrInvalidKey,
		},
		{
			name:    "returns ErrInvalidKey for a 33-byte data key",
			setup:   func(m *mocks.MockKMSAPI) { expectDataKey(m, make([]byte, 33)) },
			wantErr: secrets.ErrInvalidKey,
		},
		{
			name:    "returns ErrInvalidKey for an empty data key",
			setup:   func(m *mocks.MockKMSAPI) { expectDataKey(m, nil) },
			wantErr: secrets.ErrInvalidKey,
		},
		{
			name: "returns ErrMalformed when the encrypted data key exceeds 65535 bytes",
			setup: func(m *mocks.MockKMSAPI) {
				m.EXPECT().GenerateDataKey(gomock.Any(), gomock.Any()).Return(&kms.GenerateDataKeyOutput{
					Plaintext:      dataKey(),
					CiphertextBlob: make([]byte, 65536),
				}, nil)
			},
			wantErr: secrets.ErrMalformed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := mocks.NewMockKMSAPI(gomock.NewController(t))
			tt.setup(m)
			c, err := secrets.NewKMS(m, testKeyID)
			require.NoError(t, err)

			got, err := c.Encrypt(context.Background(), []byte("secret value"))
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, got)
		})
	}
}

func TestKMSCipher_Encrypt_FreshNonce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{"two encrypts of the same plaintext differ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := mocks.NewMockKMSAPI(gomock.NewController(t))
			expectDataKey(m, dataKey())
			expectDataKey(m, dataKey())
			c, err := secrets.NewKMS(m, testKeyID)
			require.NoError(t, err)

			a, err := c.Encrypt(context.Background(), []byte("same input"))
			require.NoError(t, err)
			b, err := c.Encrypt(context.Background(), []byte("same input"))
			require.NoError(t, err)
			assert.NotEqual(t, a, b)
		})
	}
}

func TestKMSCipher_Decrypt(t *testing.T) {
	t.Parallel()

	errKMS := errors.New("kms unavailable")
	sealOnly := func(t *testing.T, c *secrets.KMSCipher) []byte { return encryptWith(t, c) }

	tests := []struct {
		name    string
		sealed  func(t *testing.T, c *secrets.KMSCipher) []byte
		setup   func(m *mocks.MockKMSAPI)
		wantErr error
	}{
		{
			name:    "returns ErrMalformed for empty input",
			sealed:  func(*testing.T, *secrets.KMSCipher) []byte { return []byte{} },
			wantErr: secrets.ErrMalformed,
		},
		{
			name:    "returns ErrMalformed for version byte only",
			sealed:  func(*testing.T, *secrets.KMSCipher) []byte { return []byte{0x02} },
			wantErr: secrets.ErrMalformed,
		},
		{
			name: "returns ErrCipherMismatch when the version byte is 0x01",
			sealed: func(t *testing.T, c *secrets.KMSCipher) []byte {
				s := encryptWith(t, c)
				s[0] = 0x01
				return s
			},
			setup:   func(m *mocks.MockKMSAPI) { expectDataKey(m, dataKey()) },
			wantErr: secrets.ErrCipherMismatch,
		},
		{
			name: "returns ErrMalformed when the declared edk length overruns the input",
			sealed: func(*testing.T, *secrets.KMSCipher) []byte {
				return []byte{0x02, 0xFF, 0xFF, 0x01, 0x02, 0x03}
			},
			wantErr: secrets.ErrMalformed,
		},
		{
			name: "returns ErrMalformed when the input is cut inside the edk",
			sealed: func(t *testing.T, c *secrets.KMSCipher) []byte {
				return encryptWith(t, c)[:3+len(testEDK)-1]
			},
			setup:   func(m *mocks.MockKMSAPI) { expectDataKey(m, dataKey()) },
			wantErr: secrets.ErrMalformed,
		},
		{
			name:   "returns the wrapped KMS error when Decrypt fails",
			sealed: sealOnly,
			setup: func(m *mocks.MockKMSAPI) {
				expectDataKey(m, dataKey())
				m.EXPECT().Decrypt(gomock.Any(), gomock.Any()).Return(nil, errKMS)
			},
			wantErr: errKMS,
		},
		{
			name: "returns ErrDecrypt when the ciphertext is tampered",
			sealed: func(t *testing.T, c *secrets.KMSCipher) []byte {
				s := encryptWith(t, c)
				s[len(s)-1] ^= 0x01
				return s
			},
			setup: func(m *mocks.MockKMSAPI) {
				expectDataKey(m, dataKey())
				m.EXPECT().Decrypt(gomock.Any(), gomock.Any()).
					Return(&kms.DecryptOutput{Plaintext: dataKey()}, nil)
			},
			wantErr: secrets.ErrDecrypt,
		},
		{
			name:   "returns ErrDecrypt when KMS returns a different data key",
			sealed: sealOnly,
			setup: func(m *mocks.MockKMSAPI) {
				expectDataKey(m, dataKey())
				m.EXPECT().Decrypt(gomock.Any(), gomock.Any()).
					Return(&kms.DecryptOutput{Plaintext: bytes.Repeat([]byte{0x01}, 32)}, nil)
			},
			wantErr: secrets.ErrDecrypt,
		},
		{
			name:   "returns ErrInvalidKey when KMS returns a non-32-byte data key",
			sealed: sealOnly,
			setup: func(m *mocks.MockKMSAPI) {
				expectDataKey(m, dataKey())
				m.EXPECT().Decrypt(gomock.Any(), gomock.Any()).
					Return(&kms.DecryptOutput{Plaintext: make([]byte, 16)}, nil)
			},
			wantErr: secrets.ErrInvalidKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := mocks.NewMockKMSAPI(gomock.NewController(t))
			if tt.setup != nil {
				tt.setup(m)
			}
			c, err := secrets.NewKMS(m, testKeyID)
			require.NoError(t, err)

			got, err := c.Decrypt(context.Background(), tt.sealed(t, c))
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, got)
		})
	}
}
