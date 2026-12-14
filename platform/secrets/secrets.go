// Package secrets seals and opens secret values with AES-GCM, using a local key or AWS KMS.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
)

const (
	versionLocal byte = 0x01
	versionKMS   byte = 0x02
)

const (
	keySize   = 32
	nonceSize = 12
	tagSize   = 16
)

var (
	ErrLocalKeyNotAllowed = errors.New("secrets: local key not allowed outside dev and test")
	ErrInvalidKey         = errors.New("secrets: invalid key")
	ErrNotConfigured      = errors.New("secrets: no key configured")
	ErrMalformed          = errors.New("secrets: malformed ciphertext")
	ErrCipherMismatch     = errors.New("secrets: cipher version mismatch")
	ErrDecrypt            = errors.New("secrets: decryption failed")
)

type Cipher interface {
	Encrypt(ctx context.Context, plaintext []byte) ([]byte, error)
	Decrypt(ctx context.Context, ciphertext []byte) ([]byte, error)
}

func New(ctx context.Context, cfg Config, env string) (Cipher, error) {
	if cfg.KMSKeyID != "" {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			return nil, fmt.Errorf("secrets: failed to load AWS config: %w", err)
		}
		c, err := NewKMS(kms.NewFromConfig(awsCfg), cfg.KMSKeyID)
		if err != nil {
			return nil, err
		}
		return c, nil
	}

	if cfg.LocalKey != "" {
		key, err := base64.StdEncoding.DecodeString(cfg.LocalKey)
		if err != nil {
			return nil, ErrInvalidKey
		}
		c, err := NewLocal(key, env)
		if err != nil {
			return nil, err
		}
		return c, nil
	}

	return nil, ErrNotConfigured
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrInvalidKey
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrInvalidKey
	}
	return gcm, nil
}

// seal returns nonce||ciphertext||tag under a fresh random nonce.
func seal(key, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize, nonceSize+len(plaintext)+tagSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("secrets: failed to generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// open drops GCM's own error so nothing about the failure leaks beyond ErrDecrypt.
func open(key, body []byte) ([]byte, error) {
	if len(body) < nonceSize+tagSize {
		return nil, ErrMalformed
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, body[:nonceSize], body[nonceSize:], nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
