package servicetoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testCaller   = "meerkat-systemtest"
	testAudience = "meerkat-api"
)

func signServiceTokenByHand(key []byte, payloadJSON string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payloadJSON))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("service:" + encoded))
	return "st1." + encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestVerifier_Verify(t *testing.T) {
	t.Parallel()

	now := time.Now()
	key := []byte("k")
	expUnix := now.Add(TTL).Unix()
	issue := func(t *testing.T) string {
		token, err := NewSigner(key, testCaller).Issue(testAudience, now)
		require.NoError(t, err)
		return token
	}
	parts := func(t *testing.T) []string {
		p := strings.Split(issue(t), ".")
		require.Len(t, p, 3)
		return p
	}
	verifier := NewVerifier(key, testAudience)
	var nilVerifier *Verifier

	tests := []struct {
		name     string
		token    func(t *testing.T) string
		verifier *Verifier
		now      time.Time
		want     Claims
		err      error
	}{
		{
			name:     "round trip returns the claims",
			token:    issue,
			verifier: verifier,
			now:      now,
			want:     Claims{Caller: testCaller, Audience: testAudience, ExpiresAt: time.Unix(expUnix, 0).UTC()},
		},
		{
			name:     "now at exp is expired",
			token:    issue,
			verifier: verifier,
			now:      time.Unix(expUnix, 0),
			err:      ErrTokenExpired,
		},
		{
			name:     "now after exp is expired",
			token:    issue,
			verifier: verifier,
			now:      now.Add(2 * TTL),
			err:      ErrTokenExpired,
		},
		{
			name:     "another audience is refused",
			token:    issue,
			verifier: NewVerifier(key, "meerkat-loop"),
			now:      now,
			err:      ErrWrongAudience,
		},
		{
			name:     "a token from another key is invalid",
			token:    issue,
			verifier: NewVerifier([]byte("k2"), testAudience),
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "a changed payload is invalid",
			token: func(t *testing.T) string {
				p := parts(t)
				other := fmt.Sprintf(`{"iss":"meerkat-loop","aud":"meerkat-api","exp":%d}`, expUnix)
				p[1] = base64.RawURLEncoding.EncodeToString([]byte(other))
				return strings.Join(p, ".")
			},
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "a changed signature is invalid",
			token: func(t *testing.T) string {
				p := parts(t)
				p[2] = base64.RawURLEncoding.EncodeToString(make([]byte, 32))
				return strings.Join(p, ".")
			},
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "a wrong prefix is invalid",
			token: func(t *testing.T) string {
				p := parts(t)
				p[0] = "st2"
				return strings.Join(p, ".")
			},
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "padded base64 is invalid",
			token: func(t *testing.T) string {
				p := parts(t)
				p[1] += "="
				return strings.Join(p, ".")
			},
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name:     "two parts is invalid",
			token:    func(t *testing.T) string { return "st1.abc" },
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "a signed payload with an empty iss is invalid",
			token: func(t *testing.T) string {
				return signServiceTokenByHand(key, fmt.Sprintf(`{"iss":"","aud":"meerkat-api","exp":%d}`, expUnix))
			},
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name:     "a signed payload that is not JSON is invalid",
			token:    func(t *testing.T) string { return signServiceTokenByHand(key, "not-json") },
			verifier: verifier,
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name: "an empty key verifies nothing",
			token: func(t *testing.T) string {
				return signServiceTokenByHand(nil, fmt.Sprintf(`{"iss":%q,"aud":%q,"exp":%d}`, testCaller, testAudience, expUnix))
			},
			verifier: NewVerifier(nil, testAudience),
			now:      now,
			err:      ErrInvalidToken,
		},
		{
			name:     "a nil verifier verifies nothing",
			token:    func(t *testing.T) string { return "st1.a.b" },
			verifier: nilVerifier,
			now:      now,
			err:      ErrInvalidToken,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			token := tt.token(t)
			got, err := tt.verifier.Verify(token, tt.now)

			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				assert.Equal(t, Claims{}, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.True(t, strings.HasPrefix(token, "st1."))
		})
	}
}

func TestSigner_Issue(t *testing.T) {
	t.Parallel()

	now := time.Now()
	key := []byte("k")
	var nilSigner *Signer

	tests := []struct {
		name   string
		signer *Signer
		check  func(t *testing.T, token string)
		err    error
	}{
		{
			name:   "the payload holds iss aud and exp",
			signer: NewSigner(key, testCaller),
			check: func(t *testing.T, token string) {
				decoded, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
				require.NoError(t, err)
				var claims map[string]any
				require.NoError(t, json.Unmarshal(decoded, &claims))
				assert.Equal(t, map[string]any{
					"iss": testCaller,
					"aud": testAudience,
					"exp": float64(now.Add(TTL).Unix()),
				}, claims)
			},
		},
		{
			name:   "the signature is HMAC over the service prefix",
			signer: NewSigner(key, testCaller),
			check: func(t *testing.T, token string) {
				p := strings.Split(token, ".")
				require.Len(t, p, 3)
				mac := hmac.New(sha256.New, key)
				mac.Write([]byte("service:" + p[1]))
				assert.Equal(t, base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), p[2])
			},
		},
		{
			name:   "an empty key cannot issue",
			signer: NewSigner(nil, testCaller),
			err:    ErrNoKey,
		},
		{
			name:   "a nil signer cannot issue",
			signer: nilSigner,
			err:    ErrNoKey,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			token, err := tt.signer.Issue(testAudience, now)

			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				assert.Empty(t, token)
				return
			}
			require.NoError(t, err)
			tt.check(t, token)
		})
	}
}
