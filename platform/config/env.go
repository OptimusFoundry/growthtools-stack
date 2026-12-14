// Package config loads the settings every service shares from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

var ErrEmptyEnvironmentVariable = errors.New("empty environment variable")

// LoadEnv returns GO_ENV. Outside production and test it loads env.local first.
func LoadEnv() (string, error) {
	goEnv := os.Getenv("GO_ENV")
	if goEnv != "production" && goEnv != "test" {
		if err := godotenv.Load("env.local"); err != nil {
			return "", fmt.Errorf("failed to load env.local: %w", err)
		}
	}
	return goEnv, nil
}

// RequireEnv retrieves an environment variable or returns an error if empty
func RequireEnv(key string) (string, error) {
	value := os.Getenv(key)
	if value == "" {
		return "", fmt.Errorf("%s is not set: %w", key, ErrEmptyEnvironmentVariable)
	}
	return value, nil
}

// GetEnvWithDefault retrieves an environment variable or returns a default value
func GetEnvWithDefault(key, defaultValue string) string {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	return value
}
