package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type memoryObject struct {
	data []byte
	meta ports.ObjectMeta
}

// MemoryObjectStore is a concurrency-safe in-memory ports.ObjectStore fallback
// for local development and unit tests when no S3/MinIO endpoint is configured.
type MemoryObjectStore struct {
	mu      sync.RWMutex
	objects map[string]memoryObject
}

var _ ports.ObjectStore = (*MemoryObjectStore)(nil)

// NewMemoryObjectStore creates an empty in-memory object store.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{
		objects: make(map[string]memoryObject),
	}
}

func (m *MemoryObjectStore) Put(_ context.Context, key string, contentType string, _ int64, body io.Reader) (ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return ports.ObjectMeta{}, err
	}
	if body == nil {
		return ports.ObjectMeta{}, fmt.Errorf("memory objectstore: body reader is nil: %w", domain.ErrInvalidInput)
	}
	if contentType == "" {
		contentType = defaultContentType
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return ports.ObjectMeta{}, fmt.Errorf("memory objectstore: read body: %w", err)
	}
	sum := sha256.Sum256(raw)
	meta := ports.ObjectMeta{
		Key:         key,
		ContentType: contentType,
		SizeBytes:   int64(len(raw)),
		SHA256:      hex.EncodeToString(sum[:]),
	}
	m.mu.Lock()
	m.objects[key] = memoryObject{data: raw, meta: meta}
	m.mu.Unlock()
	return meta, nil
}

func (m *MemoryObjectStore) Get(_ context.Context, key string) (io.ReadCloser, ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return nil, ports.ObjectMeta{}, err
	}
	m.mu.RLock()
	obj, ok := m.objects[key]
	m.mu.RUnlock()
	if !ok {
		return nil, ports.ObjectMeta{}, fmt.Errorf("memory objectstore get %q: %w", key, domain.ErrNotFound)
	}
	cp := make([]byte, len(obj.data))
	copy(cp, obj.data)
	return io.NopCloser(bytes.NewReader(cp)), obj.meta, nil
}

func (m *MemoryObjectStore) Head(_ context.Context, key string) (ports.ObjectMeta, error) {
	if err := validateObjectKey(key); err != nil {
		return ports.ObjectMeta{}, err
	}
	m.mu.RLock()
	obj, ok := m.objects[key]
	m.mu.RUnlock()
	if !ok {
		return ports.ObjectMeta{}, fmt.Errorf("memory objectstore head %q: %w", key, domain.ErrNotFound)
	}
	return obj.meta, nil
}

func (m *MemoryObjectStore) Delete(_ context.Context, key string) error {
	if err := validateObjectKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.objects, key)
	m.mu.Unlock()
	return nil
}

func (m *MemoryObjectStore) PresignGet(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", ports.ErrUnsupported
}
