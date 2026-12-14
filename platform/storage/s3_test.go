package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"meerkat/platform/observability"
)

// s3TestConfig returns a valid Config for constructing an
// S3Uploader against a fake httptest.Server -- static fake creds, no network
// call happens during construction itself.
func s3TestConfig() Config {
	return Config{
		Type:               "s3",
		S3Bucket:           "test-bucket",
		S3Region:           "us-east-1",
		S3AccessKeyID:      "fake-access-key",
		S3SecretAccessKey:  "fake-secret-key",
		MediaPublicURLBase: "https://cdn.example.com",
	}
}

// newS3TestUploader points s3EndpointOverride at server.URL, constructs a
// *S3Uploader, and registers a t.Cleanup to reset the override to "" so state
// never leaks to other tests in this package (notably storage_test.go's New()
// dispatcher tests).
//
// These tests deliberately do NOT run in parallel with each other: they all
// mutate the same package-level s3EndpointOverride var, so serial execution
// within this file is required for correctness.
func newS3TestUploader(t *testing.T, server *httptest.Server) *S3Uploader {
	t.Helper()

	s3EndpointOverride = server.URL
	t.Cleanup(func() { s3EndpointOverride = "" })

	logger := observability.NewLogger()
	u, err := newS3Uploader(s3TestConfig(), logger)
	require.NoError(t, err)
	require.NotNil(t, u)
	return u
}

func TestS3Uploader_Upload(t *testing.T) {
	// Not t.Parallel(): every subtest below mutates the shared package-level
	// s3EndpointOverride var, so they must run serially against each other.

	t.Run("happy path PUTs the body to the fake S3 endpoint and returns URL and checksum", func(t *testing.T) {
		body := []byte("fake-bytes")

		var (
			gotMethod string
			gotPath   string
			gotBody   []byte
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			gotBody = b

			w.Header().Set("ETag", `"fake-etag"`)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		u := newS3TestUploader(t, server)

		key := "content-jobs/job1/beat1/image.png"
		result, err := u.Upload(context.Background(), key, bytes.NewReader(body), "image/png")
		require.NoError(t, err)

		assert.Equal(t, "https://cdn.example.com/"+key, result.URL)
		assert.Equal(t, sha256Hex(body), result.Checksum)

		assert.Equal(t, http.MethodPut, gotMethod)
		assert.Equal(t, "/test-bucket/"+key, gotPath)
		assert.Equal(t, body, gotBody)
	})

	t.Run("upload failure returns a wrapped error naming the bucket and key", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<Error>
  <Code>InternalError</Code>
  <Message>We encountered an internal error. Please try again.</Message>
  <RequestId>test-request-id</RequestId>
  <HostId>test-host-id</HostId>
</Error>`))
		}))
		defer server.Close()

		u := newS3TestUploader(t, server)

		key := "content-jobs/job1/beat1/image.png"
		_, err := u.Upload(context.Background(), key, bytes.NewReader([]byte("fake-bytes")), "image/png")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `failed to upload key "content-jobs/job1/beat1/image.png"`)
		assert.Contains(t, err.Error(), `s3 bucket "test-bucket"`)
	})
}

func TestS3Uploader_UploadFile(t *testing.T) {
	// Not t.Parallel(): mutates the shared s3EndpointOverride var.

	newSourceFile := func(t *testing.T, body []byte) *os.File {
		t.Helper()
		f, err := os.CreateTemp(t.TempDir(), "src-*")
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		_, err = f.Write(body)
		require.NoError(t, err)
		return f
	}

	t.Run("streams the file with its length", func(t *testing.T) {
		body := bytes.Repeat([]byte("x"), 1<<20)
		f := newSourceFile(t, body)

		var (
			gotMethod, gotPath string
			gotLength          int64
			gotBody            []byte
		)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod, gotPath, gotLength = r.Method, r.URL.Path, r.ContentLength
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			gotBody = b
			w.Header().Set("ETag", `"fake-etag"`)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		u := newS3TestUploader(t, server)

		result, err := u.UploadFile(context.Background(), "a/b.tar.gz", f, "application/gzip")
		require.NoError(t, err)

		assert.Equal(t, http.MethodPut, gotMethod)
		assert.Equal(t, "/test-bucket/a/b.tar.gz", gotPath)
		assert.Equal(t, int64(1048576), gotLength)
		assert.Equal(t, body, gotBody)
		assert.Equal(t, sha256Hex(body), result.Checksum)
		assert.Equal(t, "https://cdn.example.com/a/b.tar.gz", result.URL)
	})

	t.Run("put error is wrapped", func(t *testing.T) {
		f := newSourceFile(t, []byte("fake-bytes"))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>InternalError</Code><Message>boom</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`))
		}))
		defer server.Close()
		u := newS3TestUploader(t, server)

		_, err := u.UploadFile(context.Background(), "a/b.tar.gz", f, "application/gzip")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to upload key")
	})
}

func TestS3Uploader_Open(t *testing.T) {
	// Not t.Parallel(): mutates the shared s3EndpointOverride var.

	const noSuchKeyXML = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`

	tests := []struct {
		name    string
		key     string
		upload  bool
		body    []byte
		wantErr error
	}{
		{name: "round-trips a body uploaded via Upload", key: "transcripts/run1/t.jsonl", upload: true, body: []byte("line1\nline2\n")},
		{name: "maps NoSuchKey to ErrNotFound", key: "transcripts/missing.jsonl", wantErr: ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objects := map[string][]byte{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPut:
					b, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					objects[r.URL.Path] = b
					w.Header().Set("ETag", `"fake-etag"`)
					w.WriteHeader(http.StatusOK)
				case http.MethodGet:
					b, ok := objects[r.URL.Path]
					if !ok {
						w.Header().Set("Content-Type", "application/xml")
						w.WriteHeader(http.StatusNotFound)
						_, _ = w.Write([]byte(noSuchKeyXML))
						return
					}
					_, _ = w.Write(b)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			defer server.Close()

			u := newS3TestUploader(t, server)

			if tt.upload {
				_, err := u.Upload(context.Background(), tt.key, bytes.NewReader(tt.body), "application/x-ndjson")
				require.NoError(t, err)
			}

			rc, err := u.Open(context.Background(), tt.key)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, rc)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, rc)
			defer rc.Close()
			got, readErr := io.ReadAll(rc)
			require.NoError(t, readErr)
			assert.Equal(t, tt.body, got)
		})
	}
}

// listServer serves ListObjectsV2 over keys in pages of pageSize, using the
// page's start index as the continuation token, and records each request's
// prefix and token.
func listServer(t *testing.T, keys []string, pageSize int, requests *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		*requests = append(*requests, q.Get("prefix")+"|"+q.Get("continuation-token"))

		matching := []string{}
		for _, k := range keys {
			if strings.HasPrefix(k, q.Get("prefix")) {
				matching = append(matching, k)
			}
		}
		start := 0
		if tok := q.Get("continuation-token"); tok != "" {
			n, err := strconv.Atoi(tok)
			require.NoError(t, err)
			start = n
		}
		end := min(start+pageSize, len(matching))

		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>test-bucket</Name>`)
		fmt.Fprintf(&b, "<Prefix>%s</Prefix><KeyCount>%d</KeyCount><MaxKeys>%d</MaxKeys>", q.Get("prefix"), end-start, pageSize)
		if end < len(matching) {
			fmt.Fprintf(&b, "<IsTruncated>true</IsTruncated><NextContinuationToken>%d</NextContinuationToken>", end)
		} else {
			b.WriteString("<IsTruncated>false</IsTruncated>")
		}
		for _, k := range matching[start:end] {
			fmt.Fprintf(&b, "<Contents><Key>%s</Key><LastModified>2026-10-01T10:00:00.000Z</LastModified><Size>%d</Size></Contents>", k, len(k))
		}
		b.WriteString("</ListBucketResult>")

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(b.String()))
	}))
}

func TestS3Uploader_List(t *testing.T) {
	// Not t.Parallel(): mutates the shared s3EndpointOverride var.

	all := []string{
		"lake/inbound/a.parquet",
		"lake/inbound/b.parquet",
		"lake/inbound/c.parquet",
		"lake/platform/d.parquet",
		"lake/platform/e.parquet",
	}

	t.Run("pages through every key under the prefix only", func(t *testing.T) {
		var requests []string
		server := listServer(t, all, 2, &requests)
		defer server.Close()
		u := newS3TestUploader(t, server)

		var got []ObjectInfo
		err := u.List(context.Background(), "lake/inbound/", func(o ObjectInfo) error {
			got = append(got, o)
			return nil
		})
		require.NoError(t, err)

		require.Len(t, got, 3)
		for i, k := range all[:3] {
			assert.Equal(t, k, got[i].Key)
			assert.Equal(t, int64(len(k)), got[i].Size)
			assert.Equal(t, 2026, got[i].ModTime.Year())
		}
		assert.Equal(t, []string{"lake/inbound/|", "lake/inbound/|2"}, requests)
	})

	t.Run("stops paging at the first callback error and returns it", func(t *testing.T) {
		var requests []string
		server := listServer(t, all, 2, &requests)
		defer server.Close()
		u := newS3TestUploader(t, server)

		stop := errors.New("stop")
		calls := 0
		err := u.List(context.Background(), "lake/", func(ObjectInfo) error {
			calls++
			return stop
		})
		require.ErrorIs(t, err, stop)
		assert.Equal(t, 1, calls)
		assert.Len(t, requests, 1)
	})

	t.Run("returns an error naming the bucket when S3 fails", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>denied</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`))
		}))
		defer server.Close()
		u := newS3TestUploader(t, server)

		err := u.List(context.Background(), "lake/", func(ObjectInfo) error { return nil })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `s3 bucket "test-bucket"`)
	})
}

func TestS3Uploader_Delete(t *testing.T) {
	// Not t.Parallel(): mutates the shared s3EndpointOverride var.

	tests := []struct {
		name       string
		status     int
		body       string
		wantErr    bool
		wantErrMsg string
	}{
		{name: "issues DeleteObject and returns nil on 204", status: http.StatusNoContent},
		{
			name:   "returns nil when the key is missing",
			status: http.StatusNotFound,
			body:   `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>missing</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`,
		},
		{
			name:       "returns a wrapped error naming the bucket and key on failure",
			status:     http.StatusForbidden,
			body:       `<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>denied</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`,
			wantErr:    true,
			wantErrMsg: `s3 bucket "test-bucket"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.Path
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			u := newS3TestUploader(t, server)

			key := "lake/inbound/a.parquet"
			err := u.Delete(context.Background(), key)

			assert.Equal(t, http.MethodDelete, gotMethod)
			assert.Equal(t, "/test-bucket/"+key, gotPath)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrMsg)
				assert.Contains(t, err.Error(), key)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNewS3Uploader_ConstructionDoesNotRequireNetwork(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	u, err := newS3Uploader(s3TestConfig(), logger)
	require.NoError(t, err)
	require.NotNil(t, u)
	assert.Equal(t, "test-bucket", u.bucket)
	assert.Equal(t, "us-east-1", u.region)
	assert.Equal(t, "https://cdn.example.com", u.publicURLBase)
}

func makeDownloadPayload(size int) []byte {
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte((i*31 + i/257) % 251)
	}
	return payload
}

func TestS3Uploader_DownloadFile(t *testing.T) {
	// Not t.Parallel(): mutates the shared s3EndpointOverride var.

	modTime := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		dirtyInit []byte
		run       func(t *testing.T, dest *os.File)
	}{
		{
			name:      "downloads multi-range object in parallel 8 MiB chunks",
			dirtyInit: bytes.Repeat([]byte("stale"), 16),
			run: func(t *testing.T, dest *os.File) {
				payload := makeDownloadPayload(int(2*downloadPartSize) + 4096)
				const etag = `"multi-range-etag"`

				var (
					mu        sync.Mutex
					gotRanges []string
					gotIfMtch []string
				)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("ETag", etag)
					if r.Method == http.MethodGet {
						mu.Lock()
						gotRanges = append(gotRanges, r.Header.Get("Range"))
						gotIfMtch = append(gotIfMtch, r.Header.Get("If-Match"))
						mu.Unlock()
					}
					http.ServeContent(w, r, "snapshot.tar.zst", modTime, bytes.NewReader(payload))
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/files.tar.zst", dest)
				require.NoError(t, err)

				pos, err := dest.Seek(0, io.SeekCurrent)
				require.NoError(t, err)
				assert.Equal(t, int64(0), pos)

				got, err := io.ReadAll(dest)
				require.NoError(t, err)
				assert.Equal(t, payload, got)

				wantRanges := []string{
					fmt.Sprintf("bytes=0-%d", downloadPartSize-1),
					fmt.Sprintf("bytes=%d-%d", downloadPartSize, 2*downloadPartSize-1),
					fmt.Sprintf("bytes=%d-%d", 2*downloadPartSize, len(payload)-1),
				}
				assert.ElementsMatch(t, wantRanges, gotRanges)
				assert.Equal(t, []string{etag, etag, etag}, gotIfMtch)
			},
		},
		{
			name:      "downloads small payload with a single GET and truncates dirty file",
			dirtyInit: bytes.Repeat([]byte("dirty-bytes-"), 256),
			run: func(t *testing.T, dest *os.File) {
				payload := []byte("small-snapshot-payload")
				var (
					getCount atomic.Int32
					gotRange string
				)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						getCount.Add(1)
						gotRange = r.Header.Get("Range")
					}
					http.ServeContent(w, r, "small.tar.zst", modTime, bytes.NewReader(payload))
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/small.tar.zst", dest)
				require.NoError(t, err)

				assert.Equal(t, int32(1), getCount.Load())
				assert.Empty(t, gotRange)

				pos, err := dest.Seek(0, io.SeekCurrent)
				require.NoError(t, err)
				assert.Equal(t, int64(0), pos)

				info, err := dest.Stat()
				require.NoError(t, err)
				assert.Equal(t, int64(len(payload)), info.Size())

				got, err := io.ReadAll(dest)
				require.NoError(t, err)
				assert.Equal(t, payload, got)
			},
		},
		{
			name:      "truncates dirty file without issuing GET when object is empty",
			dirtyInit: []byte("previous-file-contents"),
			run: func(t *testing.T, dest *os.File) {
				var getCount atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						getCount.Add(1)
					}
					http.ServeContent(w, r, "empty.tar.zst", modTime, bytes.NewReader(nil))
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/empty.tar.zst", dest)
				require.NoError(t, err)

				assert.Equal(t, int32(0), getCount.Load())

				pos, err := dest.Seek(0, io.SeekCurrent)
				require.NoError(t, err)
				assert.Equal(t, int64(0), pos)

				info, err := dest.Stat()
				require.NoError(t, err)
				assert.Equal(t, int64(0), info.Size())
			},
		},
		{
			name: "rejects HeadObject response with missing Content-Length header",
			run: func(t *testing.T, dest *os.File) {
				var getCount atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						getCount.Add(1)
					}
					w.WriteHeader(http.StatusOK)
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/no-length.tar.zst", dest)
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrNotFound)
				assert.Contains(t, err.Error(), "content length")
				assert.Equal(t, int32(0), getCount.Load())
			},
		},
		{
			name: "maps 404 from HeadObject to ErrNotFound",
			run: func(t *testing.T, dest *os.File) {
				var getCount atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						getCount.Add(1)
					}
					w.WriteHeader(http.StatusNotFound)
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/missing.tar.zst", dest)
				require.ErrorIs(t, err, ErrNotFound)
				assert.Equal(t, int32(0), getCount.Load())
			},
		},
		{
			name: "fails when the object changes between ranges",
			run: func(t *testing.T, dest *os.File) {
				totalSize := 2*downloadPartSize + 1024
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodHead {
						w.Header().Set("Content-Length", strconv.FormatInt(totalSize, 10))
						w.Header().Set("ETag", `"old-etag"`)
						w.WriteHeader(http.StatusOK)
						return
					}
					w.Header().Set("Content-Type", "application/xml")
					w.WriteHeader(http.StatusPreconditionFailed)
					_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>PreconditionFailed</Code><Message>etag changed</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`))
				}))
				defer server.Close()

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/changed.tar.zst", dest)
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrNotFound)
				assert.Contains(t, err.Error(), "failed to download range")
			},
		},
		{
			name: "cancels sibling workers when a range GET returns 500",
			run: func(t *testing.T, dest *os.File) {
				totalSize := 3*downloadPartSize + 1024
				firstRange := fmt.Sprintf("bytes=0-%d", downloadPartSize-1)

				siblingStarted := make(chan struct{})
				var startOnce sync.Once
				var siblingCanceled atomic.Int32
				testDone := make(chan struct{})

				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodHead {
						w.Header().Set("Content-Length", strconv.FormatInt(totalSize, 10))
						w.Header().Set("ETag", `"cancel-etag"`)
						w.WriteHeader(http.StatusOK)
						return
					}
					if r.Header.Get("Range") == firstRange {
						select {
						case <-siblingStarted:
						case <-r.Context().Done():
							return
						case <-time.After(2 * time.Second):
						}
						w.Header().Set("Content-Type", "application/xml")
						w.WriteHeader(http.StatusInternalServerError)
						_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>InternalError</Code><Message>range failed</Message><RequestId>r</RequestId><HostId>h</HostId></Error>`))
						return
					}
					startOnce.Do(func() { close(siblingStarted) })
					select {
					case <-r.Context().Done():
						siblingCanceled.Add(1)
					case <-testDone:
					}
				}))
				defer server.Close()
				defer close(testDone)

				u := newS3TestUploader(t, server)
				err := u.DownloadFile(context.Background(), "snapshots/run1/fail.tar.zst", dest)
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrNotFound)
				assert.Contains(t, err.Error(), "failed to download range")
				assert.Eventually(t, func() bool {
					return siblingCanceled.Load() >= 1
				}, 2*time.Second, 10*time.Millisecond)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest, err := os.CreateTemp(t.TempDir(), "dl-*")
			require.NoError(t, err)
			defer dest.Close()

			if len(tt.dirtyInit) > 0 {
				_, err = dest.Write(tt.dirtyInit)
				require.NoError(t, err)
			}

			tt.run(t, dest)
		})
	}
}
