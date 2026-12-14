package secrets

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRandomToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		nBytes int
	}{
		{name: "one byte", nBytes: 1},
		{name: "sixteen bytes", nBytes: 16},
		{name: "thirty-two bytes, the hook secret size", nBytes: 32},
		{name: "length that is not a multiple of three needs no padding", nBytes: 20},
		{name: "sixty-four bytes", nBytes: 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := RandomToken(tt.nBytes)
			require.NoError(t, err)

			assert.Len(t, got, base64.RawURLEncoding.EncodedLen(tt.nBytes))
			assert.False(t, strings.ContainsAny(got, "=+/"), "token must be unpadded base64url: %q", got)

			raw, err := base64.RawURLEncoding.DecodeString(got)
			require.NoError(t, err)
			assert.Len(t, raw, tt.nBytes)
		})
	}
}

func TestRandomToken_IsRandom(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		nBytes int
		calls  int
	}{
		{name: "consecutive thirty-two byte tokens differ", nBytes: 32, calls: 2},
		{name: "a batch of sixteen byte tokens has no repeats", nBytes: 16, calls: 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			seen := make(map[string]struct{}, tt.calls)
			for i := 0; i < tt.calls; i++ {
				got, err := RandomToken(tt.nBytes)
				require.NoError(t, err)
				seen[got] = struct{}{}
			}
			assert.Len(t, seen, tt.calls)
		})
	}
}

func TestRandomToken_RejectsNonPositiveLength(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		nBytes int
	}{
		{name: "zero bytes", nBytes: 0},
		{name: "negative length", nBytes: -1},
		{name: "large negative length", nBytes: -4096},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := RandomToken(tt.nBytes)
			require.Error(t, err)
			assert.Empty(t, got)
		})
	}
}
