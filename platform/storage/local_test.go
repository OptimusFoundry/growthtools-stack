package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/observability"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestLocalUploader_UploadFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  string
		body []byte
	}{
		{name: "writes the whole file regardless of its offset", key: "snapshots/a/files.tar.gz", body: bytes.Repeat([]byte("archive"), 1000)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			src, err := os.CreateTemp(t.TempDir(), "src-*")
			require.NoError(t, err)
			defer src.Close()
			_, err = src.Write(tt.body)
			require.NoError(t, err)

			u := newLocalUploader(Config{Type: "local", LocalDir: t.TempDir(), MediaPublicURLBase: "https://cdn.example.com"}, observability.NewLogger())

			result, err := u.UploadFile(context.Background(), tt.key, src, "application/gzip")
			require.NoError(t, err)
			assert.Equal(t, sha256Hex(tt.body), result.Checksum)
			assert.Equal(t, "https://cdn.example.com/"+tt.key, result.URL)

			rc, err := u.Open(context.Background(), tt.key)
			require.NoError(t, err)
			defer rc.Close()
			got, err := io.ReadAll(rc)
			require.NoError(t, err)
			assert.Equal(t, tt.body, got)
		})
	}
}

func TestLocalUploader_Upload(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	t.Run("happy path writes file and returns checksum and public URL", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:               "local",
			LocalDir:           tempDir,
			MediaPublicURLBase: "https://cdn.example.com",
		}
		u := newLocalUploader(cfg, logger)

		key := "content-jobs/job1/beat1/image.png"
		body := []byte("fake-image-bytes")

		result, err := u.Upload(context.Background(), key, bytes.NewReader(body), "image/png")
		require.NoError(t, err)

		assert.Equal(t, sha256Hex(body), result.Checksum)
		assert.Equal(t, cfg.MediaPublicURLBase+"/"+key, result.URL)

		got, err := os.ReadFile(filepath.Join(tempDir, key))
		require.NoError(t, err)
		assert.Equal(t, body, got)
	})

	t.Run("nested key creates parent directories", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:     "local",
			LocalDir: tempDir,
		}
		u := newLocalUploader(cfg, logger)

		key := fmt.Sprintf("content-jobs/%s/%s/caption.json", uuid.New(), uuid.New())
		body := []byte(`{"caption":"hello"}`)

		_, err := u.Upload(context.Background(), key, bytes.NewReader(body), "application/json")
		require.NoError(t, err)

		got, err := os.ReadFile(filepath.Join(tempDir, key))
		require.NoError(t, err)
		assert.Equal(t, body, got)
	})

	t.Run("empty MediaPublicURLBase falls back to a bare slash-prefixed URL", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:     "local",
			LocalDir: tempDir,
			// MediaPublicURLBase intentionally left empty.
		}
		u := newLocalUploader(cfg, logger)

		key := "content-jobs/job1/beat1/image.png"
		result, err := u.Upload(context.Background(), key, bytes.NewReader([]byte("x")), "image/png")
		require.NoError(t, err)

		assert.Equal(t, "/"+key, result.URL)
	})

	t.Run("empty body succeeds with empty-byte-slice checksum and a zero-byte file", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:     "local",
			LocalDir: tempDir,
		}
		u := newLocalUploader(cfg, logger)

		key := "content-jobs/job1/beat1/empty.txt"
		result, err := u.Upload(context.Background(), key, bytes.NewReader(nil), "text/plain")
		require.NoError(t, err)

		assert.Equal(t, sha256Hex(nil), result.Checksum)

		got, err := os.ReadFile(filepath.Join(tempDir, key))
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("canceled context returns early without writing a file", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:     "local",
			LocalDir: tempDir,
		}
		u := newLocalUploader(cfg, logger)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		key := "content-jobs/job1/beat1/image.png"
		_, err := u.Upload(ctx, key, bytes.NewReader([]byte("should-not-be-written")), "image/png")
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)

		_, statErr := os.Stat(filepath.Join(tempDir, key))
		assert.True(t, os.IsNotExist(statErr), "expected no file to be written when context is already canceled")
	})

	t.Run("second upload to the same key overwrites the first", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()
		cfg := Config{
			Type:     "local",
			LocalDir: tempDir,
		}
		u := newLocalUploader(cfg, logger)

		key := "content-jobs/job1/beat1/image.png"
		first := []byte("first-body")
		second := []byte("second-body-that-is-different")

		_, err := u.Upload(context.Background(), key, bytes.NewReader(first), "image/png")
		require.NoError(t, err)

		result, err := u.Upload(context.Background(), key, bytes.NewReader(second), "image/png")
		require.NoError(t, err)
		assert.Equal(t, sha256Hex(second), result.Checksum)

		got, err := os.ReadFile(filepath.Join(tempDir, key))
		require.NoError(t, err)
		assert.Equal(t, second, got)
	})
}

func TestLocalUploader_Open(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name     string
		key      string
		upload   bool
		body     []byte
		wantErr  error
		wantAnyE bool
	}{
		{name: "returns the body previously uploaded", key: "transcripts/run1/t.jsonl", upload: true, body: []byte("line1\nline2\n")},
		{name: "returns ErrNotFound for a missing key", key: "transcripts/missing.jsonl", wantErr: ErrNotFound},
		{name: "rejects a key escaping the base dir", key: "../escape.txt", wantAnyE: true},
		{name: "rejects a nested key escaping the base dir", key: "a/../../escape.txt", wantAnyE: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			root := filepath.Join(base, "root")
			require.NoError(t, os.MkdirAll(root, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(base, "escape.txt"), []byte("secret"), 0o644))
			u := newLocalUploader(Config{Type: "local", LocalDir: root}, logger)

			if tt.upload {
				_, err := u.Upload(context.Background(), tt.key, bytes.NewReader(tt.body), "application/x-ndjson")
				require.NoError(t, err)
			}

			rc, err := u.Open(context.Background(), tt.key)
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, rc)
			case tt.wantAnyE:
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrNotFound)
				assert.Nil(t, rc)
			default:
				require.NoError(t, err)
				require.NotNil(t, rc)
				defer rc.Close()
				got, readErr := io.ReadAll(rc)
				require.NoError(t, readErr)
				assert.Equal(t, tt.body, got)
			}
		})
	}
}

func seedLocalKeys(t *testing.T, u *LocalUploader, keys []string) {
	t.Helper()
	for _, k := range keys {
		_, err := u.Upload(context.Background(), k, bytes.NewReader([]byte("body-of-"+k)), "application/octet-stream")
		require.NoError(t, err)
	}
}

func TestLocalUploader_List(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	all := []string{
		"lake/inbound/dt=2026-10-01/a.parquet",
		"lake/inbound/dt=2026-10-01/b.parquet",
		"lake/inbound/dt=2026-10-02/c.parquet",
		"lake/platform/dt=2026-10-01/d.parquet",
		"other/e.txt",
	}

	tests := []struct {
		name   string
		prefix string
		want   []string
	}{
		{name: "returns only keys under a day prefix in key order", prefix: "lake/inbound/dt=2026-10-01/", want: all[0:2]},
		{name: "returns every key under a topic prefix in key order", prefix: "lake/inbound/", want: all[0:3]},
		{name: "excludes keys outside the prefix", prefix: "lake/", want: all[0:4]},
		{name: "returns nothing for a prefix that does not exist", prefix: "lake/nothing/", want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			u := newLocalUploader(Config{Type: "local", LocalDir: t.TempDir()}, logger)
			seedLocalKeys(t, u, all)

			got := []string{}
			err := u.List(context.Background(), tt.prefix, func(o ObjectInfo) error {
				got = append(got, o.Key)
				assert.Equal(t, int64(len("body-of-"+o.Key)), o.Size)
				assert.WithinDuration(t, time.Now(), o.ModTime, time.Minute)
				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("stops at the first callback error and returns it", func(t *testing.T) {
		t.Parallel()

		u := newLocalUploader(Config{Type: "local", LocalDir: t.TempDir()}, logger)
		seedLocalKeys(t, u, all)

		stop := errors.New("stop")
		calls := 0
		err := u.List(context.Background(), "lake/", func(ObjectInfo) error {
			calls++
			return stop
		})
		require.ErrorIs(t, err, stop)
		assert.Equal(t, 1, calls)
	})
}

func TestLocalUploader_Delete(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{name: "removes an existing object", key: "lake/inbound/a.parquet"},
		{name: "returns nil for a missing key", key: "lake/inbound/missing.parquet"},
		{name: "rejects a key escaping the base dir", key: "../escape.txt", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			u := newLocalUploader(Config{Type: "local", LocalDir: dir}, logger)
			seedLocalKeys(t, u, []string{"lake/inbound/a.parquet", "lake/inbound/keep.parquet"})

			err := u.Delete(context.Background(), tt.key)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			_, statErr := os.Stat(filepath.Join(dir, tt.key))
			assert.True(t, os.IsNotExist(statErr))
			_, keepErr := os.Stat(filepath.Join(dir, "lake/inbound/keep.parquet"))
			assert.NoError(t, keepErr, "other objects are untouched")
		})
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestLocalUploader_Upload_Atomic(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	t.Run("leaves exactly the final file behind after a successful overwrite", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		u := newLocalUploader(Config{Type: "local", LocalDir: dir}, logger)
		_, err := u.Upload(context.Background(), "lake/x.parquet", bytes.NewReader([]byte("one")), "x")
		require.NoError(t, err)
		_, err = u.Upload(context.Background(), "lake/x.parquet", bytes.NewReader([]byte("two")), "x")
		require.NoError(t, err)

		entries, err := os.ReadDir(filepath.Join(dir, "lake"))
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "x.parquet", entries[0].Name())
	})

	t.Run("leaves no partial file when the body read fails", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		u := newLocalUploader(Config{Type: "local", LocalDir: dir}, logger)
		_, err := u.Upload(context.Background(), "lake/x.parquet", failingReader{err: errors.New("broken pipe")}, "x")
		require.Error(t, err)

		var listed []string
		require.NoError(t, u.List(context.Background(), "", func(o ObjectInfo) error {
			listed = append(listed, o.Key)
			return nil
		}))
		assert.Empty(t, listed)
	})

	t.Run("leaves no stray temp file when the rename fails", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		u := newLocalUploader(Config{Type: "local", LocalDir: dir}, logger)
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "lake", "x.parquet"), 0o755))

		_, err := u.Upload(context.Background(), "lake/x.parquet", bytes.NewReader([]byte("new")), "x")
		require.Error(t, err)

		entries, err := os.ReadDir(filepath.Join(dir, "lake"))
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "x.parquet", entries[0].Name())
	})
}

func newLocalTestUploader(t *testing.T, dir string) *LocalUploader {
	t.Helper()
	return newLocalUploader(Config{Type: "local", LocalDir: dir, MediaPublicURLBase: "https://cdn.example.com"}, observability.NewLogger())
}

func TestLocalUploader_DownloadFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		key       string
		seedBody  []byte
		seedKey   string
		dirtyInit []byte
		cancelCtx bool
		wantErr   error
	}{
		{
			name:     "copies an existing local file and rewinds offset to 0",
			key:      "snapshots/run1/files.tar.zst",
			seedKey:  "snapshots/run1/files.tar.zst",
			seedBody: bytes.Repeat([]byte("snapshot-data-"), 500),
		},
		{
			name:      "truncates trailing dirty bytes when copying a smaller file",
			key:       "snapshots/run1/small.tar.zst",
			seedKey:   "snapshots/run1/small.tar.zst",
			seedBody:  []byte("small-payload"),
			dirtyInit: bytes.Repeat([]byte("stale-trailing-bytes"), 100),
		},
		{
			name:    "maps missing key to ErrNotFound",
			key:     "snapshots/run1/missing.tar.zst",
			wantErr: ErrNotFound,
		},
		{
			name:    "rejects relative traversal key with ErrInvalidKey",
			key:     "../escape",
			wantErr: ErrInvalidKey,
		},
		{
			name:    "rejects absolute key with ErrInvalidKey",
			key:     "/etc/passwd",
			wantErr: ErrInvalidKey,
		},
		{
			name:      "returns context error when context is canceled",
			key:       "snapshots/run1/files.tar.zst",
			seedKey:   "snapshots/run1/files.tar.zst",
			seedBody:  []byte("data"),
			cancelCtx: true,
			wantErr:   context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			root := filepath.Join(base, "root")
			require.NoError(t, os.MkdirAll(root, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(base, "escape"), []byte("secret"), 0o644))

			u := newLocalTestUploader(t, root)
			if tt.seedKey != "" {
				_, err := u.Upload(context.Background(), tt.seedKey, bytes.NewReader(tt.seedBody), "application/zstd")
				require.NoError(t, err)
			}

			dest, err := os.CreateTemp(t.TempDir(), "dl-*")
			require.NoError(t, err)
			defer dest.Close()

			if len(tt.dirtyInit) > 0 {
				_, err = dest.Write(tt.dirtyInit)
				require.NoError(t, err)
			}

			ctx := context.Background()
			if tt.cancelCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			err = u.DownloadFile(ctx, tt.key, dest)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)

			pos, err := dest.Seek(0, io.SeekCurrent)
			require.NoError(t, err)
			assert.Equal(t, int64(0), pos)

			info, err := dest.Stat()
			require.NoError(t, err)
			assert.Equal(t, int64(len(tt.seedBody)), info.Size())

			got, err := io.ReadAll(dest)
			require.NoError(t, err)
			assert.Equal(t, tt.seedBody, got)
		})
	}
}
