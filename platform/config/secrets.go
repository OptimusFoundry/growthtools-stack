package config

import "meerkat/platform/secrets"

func LoadSecrets() secrets.Config {
	return secrets.Config{
		KMSKeyID:  GetEnvWithDefault("SECRETS_KMS_KEY_ID", ""),
		LocalKey:  GetEnvWithDefault("SECRETS_KEY", ""),
		AWSRegion: GetEnvWithDefault("AWS_REGION", "us-east-1"),
	}
}
