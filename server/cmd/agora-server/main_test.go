package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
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
			"AGORA_PASSKEY_RP_ID":        "agora.example.com",
			"AGORA_PUBLIC_URL":           "https://agora.example.com/",
		}
		cfg, err := parseConfig([]string{"-mode=api"}, func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("parseConfig env+flag: %v", err)
		}
		if cfg.Mode != modeAPI || cfg.ListenAddr != "0.0.0.0:9090" || cfg.ShutdownTimeout != 5*time.Second || cfg.StaticDir != "/srv/agora/static" || cfg.BinariesDir != "/srv/agora/binaries" || cfg.WorkerFastInterval != 2*time.Second || cfg.PasskeyRPID != "agora.example.com" || cfg.PasskeyOrigin != "https://agora.example.com" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("passkey flags override env", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{
			"AGORA_PASSKEY_RP_ID": "env.example.com",
			"AGORA_PUBLIC_URL":    "https://env.example.com",
		}
		cfg, err := parseConfig([]string{"-passkey-rp-id=flag.example.com", "-public-url=https://flag.example.com/"}, func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("parseConfig passkey flags: %v", err)
		}
		if cfg.PasskeyRPID != "flag.example.com" || cfg.PasskeyOrigin != "https://flag.example.com" {
			t.Fatalf("unexpected passkey config: rp=%q origin=%q", cfg.PasskeyRPID, cfg.PasskeyOrigin)
		}
	})

	t.Run("instance time zone", func(t *testing.T) {
		t.Parallel()
		for raw, want := range map[string]string{"": "UTC", " Asia/Tokyo ": "Asia/Tokyo"} {
			cfg, err := parseConfig(nil, func(k string) string {
				if k == "AGORA_TIMEZONE" {
					return raw
				}
				return ""
			})
			if err != nil || cfg.Location.String() != want {
				t.Errorf("AGORA_TIMEZONE=%q: got %v, %v, want %s", raw, cfg.Location, err, want)
			}
		}
		for _, bad := range []string{"Europe/Nowhere", "Local"} {
			if _, err := parseConfig([]string{"-timezone=" + bad}, func(string) string { return "" }); err == nil {
				t.Errorf("time zone %q must be refused", bad)
			}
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

func TestBuildIdentityHealthzAndStartupLog(t *testing.T) {
	origVer, origCommit := ServerVersion, ServerCommit
	ServerVersion = "1.2.3"
	ServerCommit = "abc1234"
	t.Cleanup(func() {
		ServerVersion = origVer
		ServerCommit = origCommit
	})

	if got := resolveBuildVersion(" 2.0.0 "); got != "2.0.0" {
		t.Fatalf("resolveBuildVersion = %q, want 2.0.0", got)
	}
	if got := resolveBuildVersion(""); got != "dev" {
		t.Fatalf("resolveBuildVersion empty = %q, want dev", got)
	}
	if got := resolveBuildCommit(" deadbeef "); got != "deadbeef" {
		t.Fatalf("resolveBuildCommit = %q, want deadbeef", got)
	}
	if got := resolveBuildCommit(""); got == "" {
		t.Fatal("resolveBuildCommit empty returned empty string")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC))

	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{
			Mode:            modeAPI,
			ListenAddr:      addr,
			ShutdownTimeout: 5 * time.Second,
		}, clk, logger, ln)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		cancel()
		t.Fatalf("GET /healthz failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("GET /healthz status = %d, want 200", resp.StatusCode)
	}
	var hz map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&hz); err != nil {
		cancel()
		t.Fatalf("decode /healthz: %v", err)
	}
	if hz["status"] != "ok" || hz["version"] != "1.2.3" || hz["commit"] != "abc1234" {
		cancel()
		t.Fatalf("unexpected /healthz payload: %+v", hz)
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

	logged := logBuf.String()
	for _, want := range []string{`"msg":"starting agora-server"`, `"version":"1.2.3"`, `"commit":"abc1234"`} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected startup log to contain %s, got:\n%s", want, logged)
		}
	}
}
