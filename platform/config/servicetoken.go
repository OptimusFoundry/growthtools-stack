package config

import (
	"errors"

	"meerkat/platform/secrets"
	"meerkat/platform/servicetoken"
)

var ErrServiceTokenKeyMissing = errors.New("SERVICE_TOKEN_KEY is required outside dev/test")

// The dev key is public on purpose. Only dev and test can reach it.
const devServiceTokenKey = "meerkat-dev-service-token-key"

func LoadServiceToken(env string) (servicetoken.Config, error) {
	if key := GetEnvWithDefault("SERVICE_TOKEN_KEY", ""); key != "" {
		return servicetoken.Config{Key: key}, nil
	}
	if secrets.LocalKeyAllowed(env) {
		return servicetoken.Config{Key: devServiceTokenKey}, nil
	}
	return servicetoken.Config{}, ErrServiceTokenKeyMissing
}
