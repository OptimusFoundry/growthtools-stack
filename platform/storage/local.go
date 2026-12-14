package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"meerkat/platform/observability"
)

// LocalUploader is the dev/test Uploader implementation. It writes uploads to
// a local directory on disk -- no localstack container or network access
// required.
type LocalUploader struct {
	localDir      string
	publicURLBase string
	logger        *observability.Logger
}

func newLocalUploader(cfg Config, logger *observability.Logger) *LocalUploader {
	return &LocalUploader{
		localDir:      cfg.LocalDir,
		publicURLBase: cfg.MediaPublicURLBase,
		logger:        logger,
	}
}

func (u *LocalUploader) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsLocal(key) {
		return nil, fmt.Errorf("storage: key %q escapes the base directory", key)
	}

	f, err := os.Open(filepath.Join(u.localDir, key))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("storage: key %q: %w", key, ErrNotFound)
		}
		return nil, fmt.Errorf("storage: failed to open local object for key %q: %w", key, err)
	}
	return f, nil
}

const (
	tempFilePrefix = ".upload-"
	tempFileSuffix = ".tmp"
)

func isTempFile(name string) bool {
	return strings.HasPrefix(name, tempFilePrefix) && strings.HasSuffix(name, tempFileSuffix)
}

// List walks only the deepest directory the prefix names, then filters by the
// full prefix, so a partial last segment still matches.
func (u *LocalUploader) List(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	if prefix != "" && !filepath.IsLocal(prefix) {
		return fmt.Errorf("storage: prefix %q escapes the base directory", prefix)
	}

	startDir := ""
	if i := strings.LastIndex(prefix, "/"); i >= 0 {
		startDir = prefix[:i]
	}

	err := filepath.WalkDir(filepath.Join(u.localDir, startDir), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() || isTempFile(d.Name()) {
			return nil
		}

		rel, err := filepath.Rel(u.localDir, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		return fn(ObjectInfo{Key: key, Size: info.Size(), ModTime: info.ModTime()})
	})
	if err != nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (u *LocalUploader) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsLocal(key) {
		return fmt.Errorf("storage: key %q escapes the base directory", key)
	}

	if err := os.Remove(filepath.Join(u.localDir, key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: failed to delete local object for key %q: %w", key, err)
	}
	return nil
}

// Upload reads body fully into memory, computes its SHA-256 checksum, and
// writes it to localDir/key on disk via a sibling temp file and rename, so a
// reader or List never sees a partial object. contentType is accepted for
// interface conformance but is otherwise unused -- there is no metadata store
// for local files.
func (u *LocalUploader) Upload(ctx context.Context, key string, body io.Reader, contentType string) (UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return UploadResult{}, err
	}

	data, err := io.ReadAll(body)
	if err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to read upload body: %w", err)
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])

	path := filepath.Join(u.localDir, key)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		wrapped := fmt.Errorf("storage: failed to create local upload directory for key %q: %w", key, err)
		u.logger.Error(ctx, "local upload failed", wrapped)
		return UploadResult{}, wrapped
	}
	if err := writeFileAtomic(path, bytes.NewReader(data)); err != nil {
		wrapped := fmt.Errorf("storage: failed to write local upload for key %q: %w", key, err)
		u.logger.Error(ctx, "local upload failed", wrapped)
		return UploadResult{}, wrapped
	}

	return UploadResult{
		URL:      u.publicURLBase + "/" + key,
		Checksum: checksum,
	}, nil
}

// UploadFile streams f from offset 0 to localDir/key, hashing as it copies.
// The caller owns f.
func (u *LocalUploader) UploadFile(ctx context.Context, key string, f *os.File, contentType string) (UploadResult, error) {
	if err := ctx.Err(); err != nil {
		return UploadResult{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to rewind upload file: %w", err)
	}

	hash := sha256.New()
	path := filepath.Join(u.localDir, key)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		wrapped := fmt.Errorf("storage: failed to create local upload directory for key %q: %w", key, err)
		u.logger.Error(ctx, "local upload failed", wrapped)
		return UploadResult{}, wrapped
	}
	if err := writeFileAtomic(path, io.TeeReader(f, hash)); err != nil {
		wrapped := fmt.Errorf("storage: failed to write local upload for key %q: %w", key, err)
		u.logger.Error(ctx, "local upload failed", wrapped)
		return UploadResult{}, wrapped
	}

	return UploadResult{
		URL:      u.publicURLBase + "/" + key,
		Checksum: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

func (u *LocalUploader) DownloadFile(ctx context.Context, key string, f *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel := filepath.FromSlash(key)
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("storage: key %q: %w", key, ErrInvalidKey)
	}

	src, err := os.Open(filepath.Join(u.localDir, rel))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("storage: key %q: %w", key, ErrNotFound)
		}
		return fmt.Errorf("storage: failed to open local object for key %q: %w", key, err)
	}
	defer src.Close()

	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("storage: failed to truncate download file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("storage: failed to rewind download file: %w", err)
	}
	if _, err := io.Copy(f, src); err != nil {
		return fmt.Errorf("storage: failed to copy local object for key %q: %w", key, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("storage: failed to rewind download file: %w", err)
	}
	return nil
}

func writeFileAtomic(path string, src io.Reader) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), tempFilePrefix+"*"+tempFileSuffix)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	if _, err = io.Copy(tmp, src); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
