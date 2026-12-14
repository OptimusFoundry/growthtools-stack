package secrets

import (
	"context"
)

func LocalKeyAllowed(env string) bool {
	switch env {
	case "", "development", "dev", "test":
		return true
	}
	return false
}

type LocalCipher struct {
	key []byte
}

func NewLocal(key []byte, env string) (*LocalCipher, error) {
	if !LocalKeyAllowed(env) {
		return nil, ErrLocalKeyNotAllowed
	}
	if len(key) != keySize {
		return nil, ErrInvalidKey
	}
	return &LocalCipher{key: append([]byte(nil), key...)}, nil
}

func (c *LocalCipher) Encrypt(ctx context.Context, plaintext []byte) ([]byte, error) {
	body, err := seal(c.key, plaintext)
	if err != nil {
		return nil, err
	}
	return append([]byte{versionLocal}, body...), nil
}

func (c *LocalCipher) Decrypt(ctx context.Context, sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, ErrMalformed
	}
	if sealed[0] != versionLocal {
		return nil, ErrCipherMismatch
	}
	return open(c.key, sealed[1:])
}
