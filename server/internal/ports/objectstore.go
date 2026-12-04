package ports

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrUnsupported is returned by port methods that a particular backend does
// not implement (for example, ObjectStore.PresignGet on a backend without
// presigned URLs).
var ErrUnsupported = errors.New("operation unsupported by backend")

// ObjectMeta describes a stored binary object.
type ObjectMeta struct {
	Key         string
	ContentType string
	SizeBytes   int64
	SHA256      string
}

// ObjectStore persists immutable binary objects addressed by object key.
// Writes are always performed outside PostgreSQL transactions; orphaned keys
// from rolled-back transactions are reclaimed by a background GC sweep.
type ObjectStore interface {
	Put(ctx context.Context, key string, contentType string, size int64, body io.Reader) (ObjectMeta, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectMeta, error)
	Head(ctx context.Context, key string) (ObjectMeta, error)
	Delete(ctx context.Context, key string) error
	// PresignGet returns a short-lived download URL when supported by the backend.
	// Implementations that do not support presigning return ErrUnsupported.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
}
