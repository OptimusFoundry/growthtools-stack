// Package servicetoken signs and verifies short-lived tokens that one service
// presents to another, using one shared HMAC key.
package servicetoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// TTL is the lifetime of an issued token. The client issues a new token for each request.
const TTL = 60 * time.Second

const tokenPrefix = "st1"

var b64 = base64.RawURLEncoding.Strict()

var (
	ErrNoKey         = errors.New("servicetoken: no key")
	ErrInvalidToken  = errors.New("servicetoken: invalid token")
	ErrTokenExpired  = errors.New("servicetoken: token expired")
	ErrWrongAudience = errors.New("servicetoken: wrong audience")
)

// Config holds the shared key, loaded by platform/config.
type Config struct {
	Key string
}

// Claims are the verified claims of a token.
type Claims struct {
	Caller, Audience string
	ExpiresAt        time.Time
}

type payload struct {
	Iss string `json:"iss"`
	Aud string `json:"aud"`
	Exp int64  `json:"exp"`
}

// Signer issues tokens as one caller.
type Signer struct {
	key    []byte
	caller string
}

func NewSigner(key []byte, caller string) *Signer {
	return &Signer{key: append([]byte(nil), key...), caller: caller}
}

func (s *Signer) Issue(audience string, now time.Time) (string, error) {
	if s == nil || len(s.key) == 0 {
		return "", ErrNoKey
	}
	raw, err := json.Marshal(payload{Iss: s.caller, Aud: audience, Exp: now.Add(TTL).Unix()})
	if err != nil {
		return "", err
	}
	encoded := b64.EncodeToString(raw)
	return tokenPrefix + "." + encoded + "." + b64.EncodeToString(sign(s.key, encoded)), nil
}

// Verifier accepts tokens addressed to one service.
type Verifier struct {
	key  []byte
	self string
}

func NewVerifier(key []byte, self string) *Verifier {
	return &Verifier{key: append([]byte(nil), key...), self: self}
}

func (v *Verifier) Verify(token string, now time.Time) (Claims, error) {
	if v == nil || len(v.key) == 0 {
		return Claims{}, ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenPrefix {
		return Claims{}, ErrInvalidToken
	}
	raw, err := b64.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	if !hmac.Equal(sig, sign(v.key, parts[1])) {
		return Claims{}, ErrInvalidToken
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Claims{}, ErrInvalidToken
	}
	if p.Iss == "" || p.Exp == 0 {
		return Claims{}, ErrInvalidToken
	}
	exp := time.Unix(p.Exp, 0)
	if !now.Before(exp) {
		return Claims{}, ErrTokenExpired
	}
	if p.Aud != v.self {
		return Claims{}, ErrWrongAudience
	}
	return Claims{Caller: p.Iss, Audience: p.Aud, ExpiresAt: exp.UTC()}, nil
}

func sign(key []byte, encodedPayload string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("service:" + encodedPayload))
	return mac.Sum(nil)
}
