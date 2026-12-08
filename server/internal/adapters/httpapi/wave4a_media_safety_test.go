package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func zipFilesWith(t *testing.T, names ...string) []*zip.File {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr.File
}

func TestWave4AZipPreviewRefusal(t *testing.T) {
	if got := zipPreviewRefusal(zipFilesWith(t, "a.txt", "b.txt")); got != "" {
		t.Fatalf("small archive refused: %q", got)
	}
	many := make([]*zip.File, maxZipPreviewEntries+1)
	for i := range many {
		many[i] = &zip.File{}
	}
	if got := zipPreviewRefusal(many); got != "too_many_entries" {
		t.Fatalf("many entries = %q", got)
	}
	huge := []*zip.File{
		{FileHeader: zip.FileHeader{UncompressedSize64: maxZipPreviewUncompressed / 2}},
		{FileHeader: zip.FileHeader{UncompressedSize64: maxZipPreviewUncompressed/2 + 1}},
	}
	if got := zipPreviewRefusal(huge); got != "uncompressed_too_large" {
		t.Fatalf("declared bomb = %q", got)
	}
	overflow := []*zip.File{
		{FileHeader: zip.FileHeader{UncompressedSize64: ^uint64(0)}},
		{FileHeader: zip.FileHeader{UncompressedSize64: 10}},
	}
	if got := zipPreviewRefusal(overflow); got != "uncompressed_too_large" {
		t.Fatalf("overflowing sizes = %q", got)
	}
}

func TestWave4AMediaDecodePoolIsBounded(t *testing.T) {
	var releases []func()
	for i := 0; i < mediaDecodeConcurrency; i++ {
		rel, err := acquireMediaDecode(context.Background())
		if err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		releases = append(releases, rel)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := acquireMediaDecode(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("saturated pool err = %v, want deadline exceeded", err)
	}
	releases[0]()
	rel, err := acquireMediaDecode(context.Background())
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	rel()
	releases[1]()
}

func TestWave4AThumbnailLimits(t *testing.T) {
	if maxThumbnailPixels > 32_000_000 {
		t.Fatalf("thumbnail pixel ceiling %d is too high for bounded decoding", maxThumbnailPixels)
	}
	if maxWebPThumbnailBytes > maxCacheableThumbBytes {
		t.Fatalf("WebP passthrough ceiling %d exceeds the cacheable thumbnail size", maxWebPThumbnailBytes)
	}
}
