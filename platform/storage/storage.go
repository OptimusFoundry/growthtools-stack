// Package storage provides object-storage upload for media uploaded by the
// application: images, documents, and other user-supplied files. Two
// implementations: S3Uploader (production) and LocalUploader (dev/tests --
// no localstack container needed).
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"meerkat/platform/observability"
)

// UploadResult carries what every caller needs after a successful upload.
type UploadResult struct {
	URL      string
	Checksum string // SHA-256 hex digest of the uploaded body
}

// Uploader is the single storage seam every media-producing caller in this
// codebase uses. Implementations: S3Uploader, LocalUploader.
type Uploader interface {
	Upload(ctx context.Context, key string, body io.Reader, contentType string) (UploadResult, error)
	Open(ctx context.Context, key string) (io.ReadCloser, error)
}

// ObjectInfo describes one stored object as seen by Objects.List.
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Objects extends Uploader with the enumeration and removal the retention
// sweeper needs.
type Objects interface {
	Uploader
	List(ctx context.Context, prefix string, fn func(ObjectInfo) error) error
	Delete(ctx context.Context, key string) error
}

var (
	ErrNotFound   = errors.New("storage: object not found")
	ErrInvalidKey = errors.New("storage: invalid key")
)

// NewObjects dispatches like New but returns the Objects superset.
func NewObjects(cfg Config, logger *observability.Logger) (Objects, error) {
	switch cfg.Type {
	case "s3":
		return newS3Uploader(cfg, logger)
	case "local":
		return newLocalUploader(cfg, logger), nil
	default:
		return nil, fmt.Errorf("storage: unknown STORAGE_TYPE %q (want \"s3\" or \"local\")", cfg.Type)
	}
}

// FileObjects adds streaming upload from a file, for archives too large to
// hold in memory.
type FileObjects interface {
	Objects
	UploadFile(ctx context.Context, key string, f *os.File, contentType string) (UploadResult, error)
	DownloadFile(ctx context.Context, key string, f *os.File) error
}

// NewFileObjects dispatches like NewObjects but returns the FileObjects superset.
func NewFileObjects(cfg Config, logger *observability.Logger) (FileObjects, error) {
	switch cfg.Type {
	case "s3":
		return newS3Uploader(cfg, logger)
	case "local":
		return newLocalUploader(cfg, logger), nil
	default:
		return nil, fmt.Errorf("storage: unknown STORAGE_TYPE %q (want \"s3\" or \"local\")", cfg.Type)
	}
}

// New dispatches to a concrete Uploader based on cfg.Type ("s3" | "local").
// Returns an error for any other Type value.
func New(cfg Config, logger *observability.Logger) (Uploader, error) {
	switch cfg.Type {
	case "s3":
		return newS3Uploader(cfg, logger)
	case "local":
		return newLocalUploader(cfg, logger), nil
	default:
		return nil, fmt.Errorf("storage: unknown STORAGE_TYPE %q (want \"s3\" or \"local\")", cfg.Type)
	}
}
