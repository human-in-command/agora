package s3_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/s3"
	"agora/server/internal/domain"
)

func startTestMinIO(t *testing.T) *s3.ObjectStore {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping S3 integration test in -short mode")
	}

	if endpoint := os.Getenv("AGORA_TEST_S3_ENDPOINT"); endpoint != "" {
		accessKey := envOrDefault("AGORA_TEST_S3_ACCESS_KEY", "minioadmin")
		secretKey := envOrDefault("AGORA_TEST_S3_SECRET_KEY", "minioadmin")
		bucket := envOrDefault("AGORA_TEST_S3_BUCKET", "agora-test")
		store, err := s3.NewObjectStore(s3.Config{
			Endpoint:  endpoint,
			AccessKey: accessKey,
			SecretKey: secretKey,
			Bucket:    bucket,
		})
		if err != nil {
			t.Fatalf("NewObjectStore: %v", err)
		}
		t.Cleanup(store.CloseIdleConnections)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := store.EnsureBucket(ctx); err != nil {
			t.Fatalf("EnsureBucket: %v", err)
		}
		return store
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping s3 integration test: AGORA_TEST_S3_ENDPOINT not set and docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping s3 integration test: docker daemon unavailable: %v", err)
	}

	const (
		rootUser = "minioadmin"
		rootPass = "minioadmin123"
	)
	cmd := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "MINIO_ROOT_USER="+rootUser,
		"-e", "MINIO_ROOT_PASSWORD="+rootPass,
		"quay.io/minio/minio:latest",
		"server", "/data",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("skipping s3 integration test: failed to start minio container: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	containerID := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerID).Run()
	})

	portOut, err := exec.Command("docker", "port", containerID, "9000/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port failed: %v (%s)", err, string(portOut))
	}
	endpoint := firstMappedAddr(string(portOut))
	if endpoint == "" {
		t.Fatalf("could not parse docker port output: %q", string(portOut))
	}

	store, err := s3.NewObjectStore(s3.Config{
		Endpoint:       endpoint,
		AccessKey:      rootUser,
		SecretKey:      rootPass,
		Bucket:         "agora-test",
		RequestTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewObjectStore: %v", err)
	}
	t.Cleanup(store.CloseIdleConnections)

	deadline := time.Now().Add(30 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := store.EnsureBucket(ctx)
		cancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("minio container did not become ready at %s", endpoint)
	}
	return store
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func firstMappedAddr(portOutput string) string {
	for _, line := range strings.Split(portOutput, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		host, port, err := net.SplitHostPort(line)
		if err != nil {
			continue
		}
		if host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		return net.JoinHostPort(host, port)
	}
	return ""
}

func TestS3Integration(t *testing.T) {
	store := startTestMinIO(t)
	ctx := context.Background()

	// EnsureBucket must be idempotent.
	if err := store.EnsureBucket(ctx); err != nil {
		t.Fatalf("second EnsureBucket failed: %v", err)
	}

	payload := []byte("hello agora object storage binary payload")
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])
	key := "attachments/u-1/42/100/" + wantSHA

	// Put.
	meta, err := store.Put(ctx, key, "text/plain; charset=utf-8", int64(len(payload)), bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if meta.Key != key || meta.SizeBytes != int64(len(payload)) || meta.SHA256 != wantSHA || meta.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("unexpected Put meta: %+v", meta)
	}

	// Head.
	headMeta, err := store.Head(ctx, key)
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if headMeta.SizeBytes != int64(len(payload)) || headMeta.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("unexpected Head meta: %+v", headMeta)
	}

	// Get.
	rc, getMeta, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer func() { _ = rc.Close() }()

	gotBytes, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read Get body: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) || getMeta.SizeBytes != int64(len(payload)) {
		t.Fatalf("Get mismatch: len=%d meta=%+v", len(gotBytes), getMeta)
	}

	// PresignGet + HTTP fetch with dedicated transport closed after check.
	presignedURL, err := store.PresignGet(ctx, key, 2*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	httpTransport := &http.Transport{}
	defer httpTransport.CloseIdleConnections()
	httpClient := &http.Client{Timeout: 5 * time.Second, Transport: httpTransport}

	resp, err := httpClient.Get(presignedURL)
	if err != nil {
		t.Fatalf("HTTP GET presigned URL: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("presigned GET status: got %d, want 200", resp.StatusCode)
	}
	presignedBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read presigned body: %v", err)
	}
	if !bytes.Equal(presignedBody, payload) {
		t.Fatalf("presigned body mismatch: got %q, want %q", presignedBody, payload)
	}

	// Delete + verify ErrNotFound on Head and Get.
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Head(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Head after Delete: expected ErrNotFound, got %v", err)
	}
	if rc2, _, err := store.Get(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		if rc2 != nil {
			_ = rc2.Close()
		}
		t.Fatalf("Get after Delete: expected ErrNotFound, got %v", err)
	}
	// Idempotent Delete on missing key.
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("idempotent Delete: %v", err)
	}
}
