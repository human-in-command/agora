package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
)

// GH #31: the actions poll tells a connector that its own configuration
// changed, and only its own.
func TestConnectorActionsSignalConfigChange(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-config-signal")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-config-signal")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-config-signal",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     eph,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org One",
		"personal_code":     "owner-secret-code-1234",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "agora_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	opHeaders := map[string]string{
		"Cookie":            cookieHeader,
		"X-Agora-Interface": "1",
	}

	enroll := func(machine string) map[string]string {
		t.Helper()
		resp, raw := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": machine, "account": "owner", "kind": "machine",
		}, nil)
		var enr struct {
			UserCode   string `json:"user_code"`
			DeviceCode string `json:"device_code"`
		}
		if resp.StatusCode != http.StatusCreated || json.Unmarshal(raw, &enr) != nil {
			t.Fatalf("enroll %s status=%d body=%s", machine, resp.StatusCode, raw)
		}
		if resp, raw := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enr.UserCode+"/approve", map[string]any{}, opHeaders); resp.StatusCode != http.StatusOK {
			t.Fatalf("approve %s status=%d body=%s", machine, resp.StatusCode, raw)
		}
		_, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": enr.DeviceCode}, nil)
		var tok struct {
			Token string `json:"token"`
		}
		if json.Unmarshal(raw, &tok) != nil || tok.Token == "" {
			t.Fatalf("token %s body=%s", machine, raw)
		}
		return map[string]string{"X-Agora-Token": tok.Token}
	}
	machA, machB := enroll("machine-a"), enroll("machine-b")

	choose := func(machine, kind, key, state string) {
		t.Helper()
		var machineID int64
		if err := pool.QueryRow(context.Background(), `SELECT id FROM machines WHERE name = $1`, machine).Scan(&machineID); err != nil {
			t.Fatal(err)
		}
		if resp, raw := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/machines/choices", map[string]any{
			"machine_id": machineID, "kind": kind, "key": key, "state": state,
		}, opHeaders); resp.StatusCode != http.StatusOK {
			t.Fatalf("choice %s %s status=%d body=%s", kind, key, resp.StatusCode, raw)
		}
	}
	config := func(h map[string]string) string {
		t.Helper()
		_, raw := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/config", nil, h)
		var out struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &out) != nil || out.Version == "" {
			t.Fatalf("config without a version: %s", raw)
		}
		return out.Version
	}
	// poll: one actions poll of a connector that last read `known`.
	poll := func(h map[string]string, known, wait string) string {
		t.Helper()
		resp, raw := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait="+wait+"&configuration="+url.QueryEscape(known), nil, h)
		var out struct {
			Configuration string `json:"configuration"`
			Actions       []any  `json:"actions"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil || len(out.Actions) != 0 {
			t.Errorf("poll status=%d body=%s", resp.StatusCode, raw)
		}
		return out.Configuration
	}

	// Every kind of choice, then its withdrawal, is told on the next poll of
	// machine A, under the version its configuration then carries; machine B
	// hears nothing.
	knownB := config(machB)
	for _, kind := range []string{"tool", "root", "trusted_root", "tool_account", "repository"} {
		key := "/srv/work"
		switch kind {
		case "tool":
			key = "claude-code"
		case "tool_account":
			key = "1"
		}
		for _, state := range []string{"confirmed", "excluded"} {
			known := config(machA)
			choose("machine-a", kind, key, state)
			start := time.Now()
			got := poll(machA, known, "20")
			if got == known || got != config(machA) {
				t.Errorf("%s %s: polled %q, read before %q, now %q", kind, state, got, known, config(machA))
			}
			if time.Since(start) > 10*time.Second {
				t.Errorf("%s %s: the poll waited although the configuration had changed", kind, state)
			}
		}
	}
	if got := poll(machB, knownB, "0"); got != knownB {
		t.Errorf("machine B told %q for a change on machine A, want %q", got, knownB)
	}

	// Nothing changed: the poll waits its full turn and tells the same version,
	// even when a choice is written again as it was.
	known := config(machA)
	start := time.Now()
	done := make(chan string, 1)
	go func() { done <- poll(machA, known, "2") }()
	time.Sleep(300 * time.Millisecond)
	choose("machine-a", "tool", "claude-code", "excluded")
	choose("machine-b", "tool", "claude-code", "confirmed")
	if got := <-done; got != known {
		t.Errorf("unchanged configuration: told %q, want %q", got, known)
	}
	if d := time.Since(start); d < 1900*time.Millisecond {
		t.Errorf("unchanged configuration: the poll ended after %s, want its full turn", d)
	}

	// A connector already waiting is woken by the change.
	for _, write := range []func(){
		func() { choose("machine-a", "tool", "claude-code", "confirmed") },
		func() { // the installer, from the machine itself
			rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
				"repositories": map[string]string{"/srv/other": "confirmed"},
			}, machA)
		},
	} {
		known = config(machA)
		start = time.Now()
		go func() { done <- poll(machA, known, "30") }()
		time.Sleep(300 * time.Millisecond)
		write()
		if got := <-done; got == known || got != config(machA) {
			t.Errorf("waiting connector told %q, want the new version %q", got, config(machA))
		}
		if d := time.Since(start); d > 15*time.Second {
			t.Errorf("waiting connector woken after %s", d)
		}
	}
}
