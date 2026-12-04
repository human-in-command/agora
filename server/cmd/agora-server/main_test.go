package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/ports"
)

func TestParseConfig(t *testing.T) {
	t.Parallel()

	t.Run("defaults", func(t *testing.T) {
		t.Parallel()
		cfg, err := parseConfig(nil, func(string) string { return "" })
		if err != nil {
			t.Fatalf("parseConfig defaults: %v", err)
		}
		if cfg.Mode != modeAll || cfg.ListenAddr != "127.0.0.1:8080" || cfg.ShutdownTimeout != 10*time.Second {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
	})

	t.Run("env and flag override", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{
			"AGORA_MODE":                 "worker",
			"AGORA_LISTEN":               "0.0.0.0:9090",
			"AGORA_SHUTDOWN_TIMEOUT":     "5s",
			"AGORA_STATIC_DIR":           "/srv/agora/static",
			"AGORA_BINARIES_DIR":         "/srv/agora/binaries",
			"AGORA_WORKER_FAST_INTERVAL": "2s",
		}
		cfg, err := parseConfig([]string{"-mode=api"}, func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("parseConfig env+flag: %v", err)
		}
		if cfg.Mode != modeAPI || cfg.ListenAddr != "0.0.0.0:9090" || cfg.ShutdownTimeout != 5*time.Second || cfg.StaticDir != "/srv/agora/static" || cfg.BinariesDir != "/srv/agora/binaries" || cfg.WorkerFastInterval != 2*time.Second {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("rejects invalid mode", func(t *testing.T) {
		t.Parallel()
		if _, err := parseConfig([]string{"-mode=invalid"}, func(string) string { return "" }); err == nil {
			t.Fatal("expected error for invalid mode")
		}
	})
}

func TestHealthEndpoint(t *testing.T) {
	t.Parallel()

	fixed := time.Date(2026, 12, 1, 12, 30, 0, 0, time.UTC)
	clk := ports.NewFakeClock(fixed)
	handler := newHandler(clk)

	req := httptest.NewRequest(http.MethodGet, "/api/v3/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/health status = %d, want 200", rec.Code)
	}

	var body healthPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal health payload: %v", err)
	}
	if body.Status != "ok" {
		t.Fatalf("body.Status = %q, want ok", body.Status)
	}
	if body.ServerTime != fixed.Format(time.RFC3339Nano) {
		t.Fatalf("body.ServerTime = %q, want %q", body.ServerTime, fixed.Format(time.RFC3339Nano))
	}
	if body.DeepCheck {
		t.Fatal("expected deep_check=false")
	}

	// Wrong HTTP method returns 405 via net/http ServeMux.
	postReq := httptest.NewRequest(http.MethodPost, "/api/v3/health", nil)
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v3/health status = %d, want 405", postRec.Code)
	}
}

func TestRunGracefulShutdown(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	clk := ports.NewFakeClock(time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC))

	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{
			Mode:            modeAll,
			ListenAddr:      addr,
			ShutdownTimeout: 5 * time.Second,
		}, clk, logger, ln)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/v3/health")
	if err != nil {
		cancel()
		t.Fatalf("GET /api/v3/health failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("GET /api/v3/health status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned unexpected error on shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down within timeout")
	}
}
