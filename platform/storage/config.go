package storage

import "path/filepath"

// Config holds object-storage settings for uploaded media.
type Config struct {
	Type                string // "s3" | "local"
	S3Bucket            string
	S3Region            string
	S3AccessKeyID       string
	S3SecretAccessKey   string
	MediaPublicURLBase  string
	LocalDir            string // only used when Type == "local"
	S3BucketTranscripts string
	S3BucketPlugins     string
	S3BucketArtifacts   string
	S3BucketLake        string
}

func (s Config) ForBucket(bucket string) Config {
	s.S3Bucket = bucket
	if s.Type == "local" {
		s.LocalDir = filepath.Join(s.LocalDir, bucket)
	}
	return s
}
