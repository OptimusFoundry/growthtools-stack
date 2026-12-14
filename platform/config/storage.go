package config

import (
	"fmt"

	"meerkat/platform/storage"
)

func LoadStorage() (storage.Config, error) {
	var cfg storage.Config
	var err error
	cfg.Type = GetEnvWithDefault("STORAGE_TYPE", "local")
	if cfg.Type == "s3" {
		if cfg.S3Bucket, err = RequireEnv("STORAGE_S3_BUCKET"); err != nil {
			return storage.Config{}, err
		}
		if cfg.S3Region, err = RequireEnv("STORAGE_S3_REGION"); err != nil {
			return storage.Config{}, err
		}
		if cfg.S3AccessKeyID, err = RequireEnv("STORAGE_S3_ACCESS_KEY_ID"); err != nil {
			return storage.Config{}, err
		}
		if cfg.S3SecretAccessKey, err = RequireEnv("STORAGE_S3_SECRET_ACCESS_KEY"); err != nil {
			return storage.Config{}, err
		}
		if cfg.MediaPublicURLBase, err = RequireEnv("STORAGE_PUBLIC_URL_BASE"); err != nil {
			return storage.Config{}, err
		}
	} else {
		cfg.LocalDir = GetEnvWithDefault("STORAGE_LOCAL_DIR", "./tmp/media")
		cfg.MediaPublicURLBase = GetEnvWithDefault("STORAGE_PUBLIC_URL_BASE", "")
	}

	buckets := []struct {
		env string
		dst *string
	}{
		{"S3_BUCKET_TRANSCRIPTS", &cfg.S3BucketTranscripts},
		{"S3_BUCKET_PLUGINS", &cfg.S3BucketPlugins},
		{"S3_BUCKET_ARTIFACTS", &cfg.S3BucketArtifacts},
		{"S3_BUCKET_LAKE", &cfg.S3BucketLake},
	}
	for _, b := range buckets {
		*b.dst = GetEnvWithDefault(b.env, "")
		if *b.dst != "" && cfg.Type != "s3" {
			return storage.Config{}, fmt.Errorf("%s requires STORAGE_TYPE=s3 (got %q)", b.env, cfg.Type)
		}
	}
	return cfg, nil
}
