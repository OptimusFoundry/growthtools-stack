package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"

	"meerkat/platform/observability"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// S3Uploader is the production Uploader implementation, backed by an S3
// bucket.
type S3Uploader struct {
	client        *s3.Client
	bucket        string
	region        string
	publicURLBase string
	logger        *observability.Logger
}

// s3EndpointOverride, when non-empty, redirects the S3 client to a custom
// endpoint (e.g. an httptest.Server) instead of the real AWS S3 API. Empty
// in production; only ever set by same-package tests.
var s3EndpointOverride string

// newS3Uploader builds an S3Uploader from static credentials in cfg. It never
// falls back to ambient/instance credentials -- cfg is the single source of
// truth for how this uploader authenticates.
func newS3Uploader(cfg Config, logger *observability.Logger) (*S3Uploader, error) {
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion(cfg.S3Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cfg.S3AccessKeyID, cfg.S3SecretAccessKey, "",
		)),
	)
	if err != nil {
		return nil, fmt.Errorf("storage: failed to load AWS config: %w", err)
	}

	opts := []func(*s3.Options){}
	if s3EndpointOverride != "" {
		opts = append(opts, func(o *s3.Options) {
			o.BaseEndpoint = &s3EndpointOverride
			o.UsePathStyle = true
		})
	}

	return &S3Uploader{
		client:        s3.NewFromConfig(awsCfg, opts...),
		bucket:        cfg.S3Bucket,
		region:        cfg.S3Region,
		publicURLBase: cfg.MediaPublicURLBase,
		logger:        logger,
	}, nil
}

func (u *S3Uploader) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := u.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &u.bucket,
		Key:    &key,
	})
	if err != nil {
		var noSuchKey *types.NoSuchKey
		var apiErr smithy.APIError
		if errors.As(err, &noSuchKey) || (errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound")) {
			return nil, fmt.Errorf("storage: key %q in s3 bucket %q: %w", key, u.bucket, ErrNotFound)
		}
		return nil, fmt.Errorf("storage: failed to get key %q from s3 bucket %q: %w", key, u.bucket, err)
	}
	return out.Body, nil
}

func (u *S3Uploader) List(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	pager := s3.NewListObjectsV2Paginator(u.client, &s3.ListObjectsV2Input{
		Bucket: &u.bucket,
		Prefix: &prefix,
	})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("storage: failed to list prefix %q in s3 bucket %q: %w", prefix, u.bucket, err)
		}
		for _, obj := range page.Contents {
			info := ObjectInfo{Key: aws.ToString(obj.Key), Size: aws.ToInt64(obj.Size)}
			if obj.LastModified != nil {
				info.ModTime = *obj.LastModified
			}
			if err := fn(info); err != nil {
				return err
			}
		}
	}
	return nil
}

func (u *S3Uploader) Delete(ctx context.Context, key string) error {
	_, err := u.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: &u.bucket,
		Key:    &key,
	})
	if err != nil {
		var noSuchKey *types.NoSuchKey
		var apiErr smithy.APIError
		if errors.As(err, &noSuchKey) || (errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound")) {
			return nil
		}
		return fmt.Errorf("storage: failed to delete key %q from s3 bucket %q: %w", key, u.bucket, err)
	}
	return nil
}

// Upload reads body fully into memory, computes its SHA-256 checksum, and
// puts the object to S3 under key.
func (u *S3Uploader) Upload(ctx context.Context, key string, body io.Reader, contentType string) (UploadResult, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to read upload body: %w", err)
	}
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])

	_, err = u.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      &u.bucket,
		Key:         &key,
		Body:        bytes.NewReader(data),
		ContentType: &contentType,
	})
	if err != nil {
		wrapped := fmt.Errorf("storage: failed to upload key %q to s3 bucket %q: %w", key, u.bucket, err)
		u.logger.Error(ctx, "s3 upload failed", wrapped)
		return UploadResult{}, wrapped
	}

	return UploadResult{
		URL:      u.publicURLBase + "/" + key,
		Checksum: checksum,
	}, nil
}

// UploadFile hashes f from offset 0, rewinds, then puts it with an explicit
// ContentLength so the SDK streams the file instead of buffering it. The
// caller owns f.
func (u *S3Uploader) UploadFile(ctx context.Context, key string, f *os.File, contentType string) (UploadResult, error) {
	info, err := f.Stat()
	if err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to stat upload file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to rewind upload file: %w", err)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to hash upload file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return UploadResult{}, fmt.Errorf("storage: failed to rewind upload file: %w", err)
	}

	size := info.Size()
	_, err = u.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &u.bucket,
		Key:           &key,
		Body:          f,
		ContentLength: &size,
		ContentType:   &contentType,
	})
	if err != nil {
		wrapped := fmt.Errorf("storage: failed to upload key %q to s3 bucket %q: %w", key, u.bucket, err)
		u.logger.Error(ctx, "s3 upload failed", wrapped)
		return UploadResult{}, wrapped
	}

	return UploadResult{
		URL:      u.publicURLBase + "/" + key,
		Checksum: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

const (
	downloadConcurrency = 8
	downloadPartSize    = int64(8 << 20)
)

type byteRange struct {
	start int64
	end   int64
}

func isS3NotFound(err error) bool {
	var noSuchKey *types.NoSuchKey
	var notFound *types.NotFound
	var apiErr smithy.APIError
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &noSuchKey) ||
		errors.As(err, &notFound) ||
		(errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound")) ||
		(errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound)
}

func (u *S3Uploader) DownloadFile(ctx context.Context, key string, f *os.File) error {
	head, err := u.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &u.bucket,
		Key:    &key,
	})
	if err != nil {
		if isS3NotFound(err) {
			return fmt.Errorf("storage: key %q in s3 bucket %q: %w", key, u.bucket, ErrNotFound)
		}
		return fmt.Errorf("storage: failed to head key %q in s3 bucket %q: %w", key, u.bucket, err)
	}
	if head.ContentLength == nil || *head.ContentLength < 0 {
		return fmt.Errorf("storage: missing or invalid content length for key %q in s3 bucket %q", key, u.bucket)
	}

	size := *head.ContentLength
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("storage: failed to truncate download file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("storage: failed to rewind download file: %w", err)
	}
	if size == 0 {
		return nil
	}

	if size <= downloadPartSize {
		out, err := u.client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: &u.bucket,
			Key:    &key,
		})
		if err != nil {
			if isS3NotFound(err) {
				return fmt.Errorf("storage: key %q in s3 bucket %q: %w", key, u.bucket, ErrNotFound)
			}
			return fmt.Errorf("storage: failed to get key %q from s3 bucket %q: %w", key, u.bucket, err)
		}
		defer out.Body.Close()

		if _, err := io.Copy(f, out.Body); err != nil {
			return fmt.Errorf("storage: failed to write key %q from s3 bucket %q: %w", key, u.bucket, err)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("storage: failed to rewind download file: %w", err)
		}
		return nil
	}

	partCount := int((size + downloadPartSize - 1) / downloadPartSize)
	jobs := make(chan byteRange, partCount)
	for start := int64(0); start < size; start += downloadPartSize {
		jobs <- byteRange{
			start: start,
			end:   min(start+downloadPartSize-1, size-1),
		}
	}
	close(jobs)

	etag := aws.ToString(head.ETag)
	dlCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	workers := min(downloadConcurrency, partCount)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range jobs {
				if dlCtx.Err() != nil {
					return
				}
				if err := u.downloadRange(dlCtx, key, f, r.start, r.end, etag); err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("storage: failed to rewind download file: %w", err)
	}
	return nil
}

func (u *S3Uploader) downloadRange(ctx context.Context, key string, f *os.File, start, end int64, etag string) error {
	rangeHeader := fmt.Sprintf("bytes=%d-%d", start, end)
	input := &s3.GetObjectInput{
		Bucket: &u.bucket,
		Key:    &key,
		Range:  &rangeHeader,
	}
	if etag != "" {
		input.IfMatch = &etag
	}

	out, err := u.client.GetObject(ctx, input)
	if err != nil {
		if isS3NotFound(err) {
			return fmt.Errorf("storage: key %q in s3 bucket %q: %w", key, u.bucket, ErrNotFound)
		}
		return fmt.Errorf("storage: failed to download range %s of key %q from s3 bucket %q: %w", rangeHeader, key, u.bucket, err)
	}
	defer out.Body.Close()

	expected := end - start + 1
	written, err := io.Copy(io.NewOffsetWriter(f, start), out.Body)
	if err != nil {
		return fmt.Errorf("storage: failed to write range %s of key %q: %w", rangeHeader, key, err)
	}
	if written != expected {
		return fmt.Errorf("storage: short read for range %s of key %q: got %d bytes, want %d", rangeHeader, key, written, expected)
	}
	return nil
}
