package s3

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"

	"agora/server/internal/domain"
)

func TestNewObjectStoreValidation(t *testing.T) {
	if _, err := NewObjectStore(Config{Bucket: "agora"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing endpoint, got %v", err)
	}
	if _, err := NewObjectStore(Config{Endpoint: "127.0.0.1:9000"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing bucket, got %v", err)
	}
}

func TestValidateObjectKey(t *testing.T) {
	valid := []string{
		"attachments/u-1/42/100/abcdef",
		"previews/t-5/100/thumb.webp",
		"simple.bin",
	}
	for _, k := range valid {
		if err := validateObjectKey(k); err != nil {
			t.Errorf("expected key %q to be valid, got %v", k, err)
		}
	}

	invalid := []string{
		"",
		"/leading/slash",
		"attachments/../secret",
		"bad\x00key",
	}
	for _, k := range invalid {
		if err := validateObjectKey(k); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("expected ErrInvalidInput for key %q, got %v", k, err)
		}
	}
}

func TestMapMinIOError(t *testing.T) {
	notFoundErr := minio.ErrorResponse{Code: "NoSuchKey", StatusCode: http.StatusNotFound}
	if err := mapMinIOError("head", "k", notFoundErr); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	otherErr := errors.New("network timeout")
	if err := mapMinIOError("head", "k", otherErr); !errors.Is(err, otherErr) {
		t.Fatalf("expected wrapped original error, got %v", err)
	}
}

func TestPresignTTLValidation(t *testing.T) {
	store, err := NewObjectStore(Config{
		Endpoint:  "127.0.0.1:9000",
		AccessKey: "test",
		SecretKey: "test",
		Bucket:    "agora",
	})
	if err != nil {
		t.Fatalf("NewObjectStore: %v", err)
	}
	defer store.CloseIdleConnections()

	if _, err := store.PresignGet(context.Background(), "a/b", 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for zero ttl, got %v", err)
	}
	if _, err := store.PresignGet(context.Background(), "a/b", 8*24*time.Hour); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for >7d ttl, got %v", err)
	}
}
