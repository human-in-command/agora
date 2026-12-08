package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type capturedLogRecord struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

type captureLogHandler struct {
	mu      sync.Mutex
	records []capturedLogRecord
}

func (h *captureLogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *captureLogHandler) Handle(_ context.Context, r slog.Record) error {
	rec := capturedLogRecord{
		level: r.Level,
		msg:   r.Message,
		attrs: make(map[string]any),
	}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, rec)
	h.mu.Unlock()
	return nil
}
func (h *captureLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *captureLogHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *captureLogHandler) last() (capturedLogRecord, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.records) == 0 {
		return capturedLogRecord{}, false
	}
	return h.records[len(h.records)-1], true
}

func TestWriteErrorContextCancellationAndTimeout(t *testing.T) {
	t.Run("client disconnect returns 499 and logs info without error", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		req := httptest.NewRequest(http.MethodGet, "/api/v3/threads", nil)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, fmt.Errorf("query threads: %w", context.Canceled))

		if rec.Code != statusClientClosedRequest {
			t.Fatalf("status = %d, want %d", rec.Code, statusClientClosedRequest)
		}
		var env apiv3.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if env.Error != codeClientClosedRequest {
			t.Fatalf("error code = %q, want %q", env.Error, codeClientClosedRequest)
		}
		logRec, ok := h.last()
		if !ok {
			t.Fatalf("expected structured log entry")
		}
		if logRec.level != slog.LevelInfo {
			t.Fatalf("log level = %v, want INFO", logRec.level)
		}
	})

	t.Run("opaque error on canceled request context returns 499 and logs info", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/v3/threads", nil).WithContext(ctx)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, errors.New("connection reset while reading rows"))

		if rec.Code != statusClientClosedRequest {
			t.Fatalf("status = %d, want %d", rec.Code, statusClientClosedRequest)
		}
		logRec, ok := h.last()
		if !ok || logRec.level >= slog.LevelError {
			t.Fatalf("expected non-ERROR log level, got %+v", logRec)
		}
	})

	t.Run("server shutdown cancellation returns 503 and logs warn", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
		shutdownCancel()
		reqCtx := WithShutdownContext(context.Background(), shutdownCtx)
		req := httptest.NewRequest(http.MethodPost, "/api/v3/connector/acks", nil).WithContext(reqCtx)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, context.Canceled)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
		var env apiv3.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if env.Error != codeServiceUnavailable {
			t.Fatalf("error code = %q, want %q", env.Error, codeServiceUnavailable)
		}
		logRec, ok := h.last()
		if !ok {
			t.Fatalf("expected structured log entry")
		}
		if logRec.level != slog.LevelWarn {
			t.Fatalf("log level = %v, want WARN", logRec.level)
		}
	})

	t.Run("deadline exceeded returns 504 and logs warn", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		req := httptest.NewRequest(http.MethodGet, "/api/v3/threads", nil)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, fmt.Errorf("db timeout: %w", context.DeadlineExceeded))

		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusGatewayTimeout)
		}
		var env apiv3.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if env.Error != codeRequestTimeout {
			t.Fatalf("error code = %q, want %q", env.Error, codeRequestTimeout)
		}
		logRec, ok := h.last()
		if !ok || logRec.level != slog.LevelWarn {
			t.Fatalf("log level = %v, want WARN", logRec.level)
		}
	})

	t.Run("unexpected internal error still returns 500 and logs error", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		req := httptest.NewRequest(http.MethodGet, "/api/v3/threads", nil)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, errors.New("unexpected database corruption"))

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
		logRec, ok := h.last()
		if !ok || logRec.level != slog.LevelError {
			t.Fatalf("log level = %v, want ERROR", logRec.level)
		}
	})

	t.Run("domain 4xx refusal is preserved even if request context is canceled", func(t *testing.T) {
		h := &captureLogHandler{}
		logger := slog.New(h)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/v3/threads/999", nil).WithContext(ctx)
		rec := httptest.NewRecorder()

		WriteError(rec, req, logger, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the ID."))

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})

	t.Run("DecodeJSON propagates context cancellation instead of returning 422", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/v3/connector/acks", io.NopCloser(bytes.NewBufferString(`{"acks":`))).WithContext(ctx)
		rec := httptest.NewRecorder()

		var dst map[string]any
		err := DecodeJSON(rec, req, &dst, defaultMaxJSONBytes)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DecodeJSON err = %v, want context.Canceled", err)
		}
	})
}

func TestThumbnailCacheLRUAndCoalescing(t *testing.T) {
	cache := newThumbnailCache(64, 2)

	var buildCalls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	const workers = 6
	var wg sync.WaitGroup
	wg.Add(workers)
	results := make([]cachedThumbnail, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = cache.GetOrBuild("sha-a:m", func() (cachedThumbnail, error) {
				if buildCalls.Add(1) == 1 {
					close(started)
				}
				<-release
				return cachedThumbnail{contentType: "image/png", data: []byte("0123456789abcdef")}, nil
			})
		}(i)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for thumbnail build to start")
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := buildCalls.Load(); got != 1 {
		t.Fatalf("concurrent burst invoked build %d times, want 1", got)
	}
	for i := 0; i < workers; i++ {
		if errs[i] != nil || string(results[i].data) != "0123456789abcdef" {
			t.Fatalf("worker %d got (%q, %v)", i, string(results[i].data), errs[i])
		}
	}

	// Second call must hit cache without calling build.
	val, err := cache.GetOrBuild("sha-a:m", func() (cachedThumbnail, error) {
		buildCalls.Add(1)
		return cachedThumbnail{}, errors.New("unexpected rebuild")
	})
	if err != nil || string(val.data) != "0123456789abcdef" || buildCalls.Load() != 1 {
		t.Fatalf("cache hit failed: val=%+v err=%v calls=%d", val, err, buildCalls.Load())
	}

	// Inserting two more entries into a maxEntries=2 cache must evict sha-a:m.
	cache.Put("sha-b:m", cachedThumbnail{contentType: "image/png", data: []byte("bbbbbbbbbbbbbbbb")})
	cache.Put("sha-c:m", cachedThumbnail{contentType: "image/png", data: []byte("cccccccccccccccc")})
	if _, ok := cache.Get("sha-a:m"); ok {
		t.Fatalf("expected sha-a:m to be evicted by LRU cap")
	}
	if _, ok := cache.Get("sha-b:m"); !ok {
		t.Fatalf("expected sha-b:m to remain cached")
	}
	if _, ok := cache.Get("sha-c:m"); !ok {
		t.Fatalf("expected sha-c:m to remain cached")
	}
}

func TestResizeImageMaxSideFastPaths(t *testing.T) {
	nrgba := image.NewNRGBA(image.Rect(0, 0, 800, 400))
	nrgba.SetNRGBA(0, 0, color.NRGBA{R: 120, G: 200, B: 80, A: 255})
	outN := resizeImageMaxSide(nrgba, 200)
	if outN.Bounds().Dx() != 200 || outN.Bounds().Dy() != 100 {
		t.Fatalf("NRGBA resized bounds = %v, want 200x100", outN.Bounds())
	}

	rgba := image.NewRGBA(image.Rect(0, 0, 400, 800))
	rgba.SetRGBA(0, 0, color.RGBA{R: 60, G: 60, B: 60, A: 128})
	outR := resizeImageMaxSide(rgba, 200)
	if outR.Bounds().Dx() != 100 || outR.Bounds().Dy() != 200 {
		t.Fatalf("RGBA resized bounds = %v, want 100x200", outR.Bounds())
	}

	ycbcr := image.NewYCbCr(image.Rect(0, 0, 600, 300), image.YCbCrSubsampleRatio420)
	outY := resizeImageMaxSide(ycbcr, 150)
	if outY.Bounds().Dx() != 150 || outY.Bounds().Dy() != 75 {
		t.Fatalf("YCbCr resized bounds = %v, want 150x75", outY.Bounds())
	}
}
