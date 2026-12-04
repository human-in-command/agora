// Package s3 provides an S3-compatible (MinIO, AWS S3, Garage, R2)
// infrastructure adapter implementing ports.ObjectStore.
package s3

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const (
	defaultRegion         = "us-east-1"
	defaultRequestTimeout = 30 * time.Second
	maxPresignTTL         = 7 * 24 * time.Hour
	defaultContentType    = "application/octet-stream"
)

// Config configures an S3-compatible ObjectStore client.
type Config struct {
	Endpoint       string
	AccessKey      string
	SecretKey      string
	Bucket         string
	Region         string
	UseSSL         bool
	RequestTimeout time.Duration
	Transport      http.RoundTripper
}

// ObjectStore implements ports.ObjectStore backed by minio-go/v7.
type ObjectStore struct {
	client    *minio.Client
	bucket    string
	region    string
	timeout   time.Duration
	transport *http.Transport
}

// Compile-time check that *ObjectStore implements ports.ObjectStore.
var _ ports.ObjectStore = (*ObjectStore)(nil)

// NewObjectStore validates cfg and creates an S3-compatible ObjectStore.
func NewObjectStore(cfg Config) (*ObjectStore, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, fmt.Errorf("s3: endpoint is required: %w", domain.ErrInvalidInput)
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("s3: bucket is required: %w", domain.ErrInvalidInput)
	}
	region := cfg.Region
	if region == "" {
		region = defaultRegion
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}

	var ownTransport *http.Transport
	rt := cfg.Transport
	if rt == nil {
		var err error
		ownTransport, err = minio.DefaultTransport(cfg.UseSSL)
		if err != nil {
			return nil, fmt.Errorf("s3: build transport: %w", err)
		}
		rt = ownTransport
	}

	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:     credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:    cfg.UseSSL,
		Region:    region,
		Transport: rt,
	})
	if err != nil {
		return nil, fmt.Errorf("s3: create client: %w", err)
	}

	return &ObjectStore{
		client:    client,
		bucket:    cfg.Bucket,
		region:    region,
		timeout:   timeout,
		transport: ownTransport,
	}, nil
}

// CloseIdleConnections closes any idle keep-alive HTTP connections held by the
// underlying transport. Call during graceful shutdown.
func (s *ObjectStore) CloseIdleConnections() {
	if s != nil && s.transport != nil {
		s.transport.CloseIdleConnections()
	}
}

// EnsureBucket checks whether the configured bucket exists and creates it if
// missing. Safe to call repeatedly.
func (s *ObjectStore) EnsureBucket(ctx context.Context) error {
	reqCtx, cancel := s.withTimeout(ctx)
	defer cancel()

	exists, err := s.client.BucketExists(reqCtx, s.bucket)
	if err != nil {
		return fmt.Errorf("s3: check bucket %q: %w", s.bucket, err)
	}
	if exists {
		return nil
	}
	if err := s.client.MakeBucket(reqCtx, s.bucket, minio.MakeBucketOptions{Region: s.region}); err != nil {
		// Handle concurrent bucket creation gracefully.
		resp := minio.ToErrorResponse(err)
		if resp.Code == "BucketAlreadyOwnedByYou" || resp.Code == "BucketAlreadyExists" {
			return nil
		}
		return fmt.Errorf("s3: create bucket %q: %w", s.bucket, err)
	}
	return nil
}

// Put streams body into S3 under key while computing its SHA-256 digest in a
// single pass. Pass size = -1 when the size is unknown ahead of time.
func (s *ObjectStore) Put(ctx context.Context, key string, contentType string, size int64, body io.Reader) (ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return ports.ObjectMeta{}, err
	}
	if body == nil {
		return ports.ObjectMeta{}, fmt.Errorf("s3: body reader is nil: %w", domain.ErrInvalidInput)
	}
	if contentType == "" {
		contentType = defaultContentType
	}

	reqCtx, cancel := s.withTimeout(ctx)
	defer cancel()

	hasher := sha256.New()
	tee := io.TeeReader(body, hasher)

	info, err := s.client.PutObject(reqCtx, s.bucket, key, tee, size, minio.PutObjectOptions{
		ContentType: contentType,
	})
	if err != nil {
		return ports.ObjectMeta{}, mapMinIOError("put", key, err)
	}

	return ports.ObjectMeta{
		Key:         key,
		ContentType: contentType,
		SizeBytes:   info.Size,
		SHA256:      hex.EncodeToString(hasher.Sum(nil)),
	}, nil
}

// Get opens an object stream for key and eagerly verifies object existence so
// missing keys return domain.ErrNotFound immediately. The caller must close
// the returned io.ReadCloser when done.
func (s *ObjectStore) Get(ctx context.Context, key string) (io.ReadCloser, ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return nil, ports.ObjectMeta{}, err
	}

	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, ports.ObjectMeta{}, mapMinIOError("get", key, err)
	}

	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close() // ensure underlying HTTP response body is closed on error
		return nil, ports.ObjectMeta{}, mapMinIOError("get", key, err)
	}

	return obj, objectMetaFromInfo(key, info), nil
}

// Head returns metadata for key without transferring the object body.
func (s *ObjectStore) Head(ctx context.Context, key string) (ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return ports.ObjectMeta{}, err
	}

	reqCtx, cancel := s.withTimeout(ctx)
	defer cancel()

	info, err := s.client.StatObject(reqCtx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return ports.ObjectMeta{}, mapMinIOError("head", key, err)
	}
	return objectMetaFromInfo(key, info), nil
}

// Delete removes key from the bucket. Deleting a non-existent key succeeds.
func (s *ObjectStore) Delete(ctx context.Context, key string) error {
	if err := validateObjectKey(key); err != nil {
		return err
	}

	reqCtx, cancel := s.withTimeout(ctx)
	defer cancel()

	if err := s.client.RemoveObject(reqCtx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return mapMinIOError("delete", key, err)
	}
	return nil
}

// PresignGet returns a SigV4 presigned GET URL valid for ttl.
func (s *ObjectStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if err := validateObjectKey(key); err != nil {
		return "", err
	}
	if ttl <= 0 || ttl > maxPresignTTL {
		return "", fmt.Errorf("s3: presign ttl %v must be within (0, 7d]: %w", ttl, domain.ErrInvalidInput)
	}

	reqCtx, cancel := s.withTimeout(ctx)
	defer cancel()

	u, err := s.client.PresignedGetObject(reqCtx, s.bucket, key, ttl, url.Values{})
	if err != nil {
		return "", mapMinIOError("presign_get", key, err)
	}
	return u.String(), nil
}

func (s *ObjectStore) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline || s.timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.timeout)
}

func objectMetaFromInfo(key string, info minio.ObjectInfo) ports.ObjectMeta {
	ct := info.ContentType
	if ct == "" {
		ct = defaultContentType
	}
	var sum string
	if info.UserMetadata != nil {
		if v, ok := info.UserMetadata["sha256"]; ok {
			sum = v
		} else if v, ok := info.UserMetadata["Sha256"]; ok {
			sum = v
		}
	}
	return ports.ObjectMeta{
		Key:         key,
		ContentType: ct,
		SizeBytes:   info.Size,
		SHA256:      sum,
	}
}

func validateObjectKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\x00") {
		return fmt.Errorf("s3: invalid object key %q: %w", key, domain.ErrInvalidInput)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == ".." {
			return fmt.Errorf("s3: path traversal in object key %q: %w", key, domain.ErrInvalidInput)
		}
	}
	return nil
}

func mapMinIOError(op, key string, err error) error {
	resp := minio.ToErrorResponse(err)
	if resp.Code == "NoSuchKey" || resp.Code == "NoSuchBucket" || resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("s3 %s %q: %w", op, key, domain.ErrNotFound)
	}
	return fmt.Errorf("s3 %s %q: %w", op, key, err)
}
