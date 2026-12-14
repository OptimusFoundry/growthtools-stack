package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

func RandomToken(nBytes int) (string, error) {
	if nBytes <= 0 {
		return "", errors.New("secrets: token length must be positive")
	}
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("secrets: read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
