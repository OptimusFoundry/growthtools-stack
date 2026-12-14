package storage

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConfig_ForBucket(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		in     Config
		bucket string
		want   Config
	}{
		{
			name:   "s3 replaces only the bucket",
			in:     Config{Type: "s3", S3Bucket: "media", S3Region: "us-east-1", S3AccessKeyID: "k", S3SecretAccessKey: "s", MediaPublicURLBase: "https://cdn", S3BucketTranscripts: "tr"},
			bucket: "transcripts",
			want:   Config{Type: "s3", S3Bucket: "transcripts", S3Region: "us-east-1", S3AccessKeyID: "k", S3SecretAccessKey: "s", MediaPublicURLBase: "https://cdn", S3BucketTranscripts: "tr"},
		},
		{
			name:   "local joins the bucket onto LocalDir and sets S3Bucket",
			in:     Config{Type: "local", LocalDir: "/var/media", S3Bucket: "media"},
			bucket: "transcripts",
			want:   Config{Type: "local", LocalDir: filepath.Join("/var/media", "transcripts"), S3Bucket: "transcripts"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			orig := tt.in
			got := tt.in.ForBucket(tt.bucket)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, orig, tt.in, "receiver must not be mutated")
		})
	}
}
