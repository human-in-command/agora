package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/ports"
)

func TestHealthMetricsAndErrorEnvelopes(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
	metrics := NewMetrics(func() DBPoolStats {
		return DBPoolStats{AcquiredConns: 1, IdleConns: 2, TotalConns: 3}
	})
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := NewRouter(Dependencies{
		Version: "test-v3",
		Clock:   clk,
		Logger:  logger,
		Metrics: metrics,
	})

	t.Run("GET /api/v3/health sets Server-Timing and X-Request-Id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v3/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("X-Request-Id") == "" {
			t.Fatal("expected non-empty X-Request-Id header")
		}
		if !strings.Contains(rec.Header().Get("Server-Timing"), "total;dur=") {
			t.Fatalf("expected Server-Timing header, got %q", rec.Header().Get("Server-Timing"))
		}
	})

	t.Run("POST /api/v3/health returns 405 JSON error envelope", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v3/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want 405", rec.Code)
		}
		var env map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode 405 body: %v", err)
		}
		if env["error"] != "method_not_allowed" {
			t.Fatalf("error = %v, want method_not_allowed", env["error"])
		}
		if env["why"] == "" || env["what_to_do"] == "" {
			t.Fatalf("expected why and what_to_do in %v", env)
		}
	})

	t.Run("GET /metrics exposes OpenMetrics counters and pool gauges", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{
			"agora_http_requests_total",
			"agora_http_request_duration_seconds_count",
			"agora_db_pool_acquired_conns 1",
			"agora_db_pool_idle_conns 2",
			"agora_db_pool_total_conns 3",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("expected %q in /metrics output:\n%s", want, body)
			}
		}
	})
}

func TestDecodeJSONStrict(t *testing.T) {
	t.Parallel()

	t.Run("rejects trailing JSON tokens", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"a":1}{"b":2}`))
		rec := httptest.NewRecorder()
		var dst map[string]any
		if err := DecodeJSON(rec, req, &dst, 1024); err == nil {
			t.Fatal("expected error for trailing JSON token")
		}
	})

	t.Run("rejects oversized body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"a":"`+strings.Repeat("x", 200)+`"}`))
		rec := httptest.NewRecorder()
		var dst map[string]any
		if err := DecodeJSON(rec, req, &dst, 64); err == nil {
			t.Fatal("expected error for oversized body")
		}
	})
}
