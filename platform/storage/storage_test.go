package storage

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/observability"
)

func TestNew(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
		assert  func(t *testing.T, got Uploader)
	}{
		{
			name: "s3 type returns a non-nil *S3Uploader with no network call required",
			cfg: Config{
				Type:               "s3",
				S3Bucket:           "test-bucket",
				S3Region:           "us-east-1",
				S3AccessKeyID:      "fake-access-key",
				S3SecretAccessKey:  "fake-secret-key",
				MediaPublicURLBase: "https://cdn.example.com",
			},
			assert: func(t *testing.T, got Uploader) {
				_, ok := got.(*S3Uploader)
				assert.True(t, ok, "expected *S3Uploader, got %T", got)
			},
		},
		{
			name: "local type returns a non-nil *LocalUploader",
			cfg: Config{
				Type:     "local",
				LocalDir: t.TempDir(),
			},
			assert: func(t *testing.T, got Uploader) {
				_, ok := got.(*LocalUploader)
				assert.True(t, ok, "expected *LocalUploader, got %T", got)
			},
		},
		{
			name:    "unknown type returns a nil Uploader and a descriptive error",
			cfg:     Config{Type: "gcs"},
			wantErr: true,
		},
		{
			name:    "empty type returns a nil Uploader and a descriptive error",
			cfg:     Config{Type: ""},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := New(tt.cfg, logger)
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, got)
				assert.Contains(t, err.Error(), "unknown STORAGE_TYPE")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			tt.assert(t, got)
		})
	}
}

func TestNewFileObjects(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name    string
		cfg     Config
		wantErr string
		assert  func(t *testing.T, got FileObjects)
	}{
		{
			name: "s3 type returns a *S3Uploader",
			cfg: Config{
				Type:              "s3",
				S3Bucket:          "test-bucket",
				S3Region:          "us-east-1",
				S3AccessKeyID:     "fake-access-key",
				S3SecretAccessKey: "fake-secret-key",
			},
			assert: func(t *testing.T, got FileObjects) {
				_, ok := got.(*S3Uploader)
				assert.True(t, ok, "expected *S3Uploader, got %T", got)
				_, hasDownload := got.(interface {
					DownloadFile(ctx context.Context, key string, f *os.File) error
				})
				assert.True(t, hasDownload, "expected FileObjects to satisfy DownloadFile")
			},
		},
		{
			name: "local type returns a *LocalUploader",
			cfg:  Config{Type: "local", LocalDir: t.TempDir()},
			assert: func(t *testing.T, got FileObjects) {
				_, ok := got.(*LocalUploader)
				assert.True(t, ok, "expected *LocalUploader, got %T", got)
				_, hasDownload := got.(interface {
					DownloadFile(ctx context.Context, key string, f *os.File) error
				})
				assert.True(t, hasDownload, "expected FileObjects to satisfy DownloadFile")
			},
		},
		{
			name:    "unknown type returns an unknown STORAGE_TYPE error",
			cfg:     Config{Type: "nope"},
			wantErr: "unknown STORAGE_TYPE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := NewFileObjects(tt.cfg, logger)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			tt.assert(t, got)
		})
	}
}
