package httpapi_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
)

func TestWarmHibernateOperatorSettingsAPI_PG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	baseNow := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	clk := &mutableClock{now: baseNow}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-warm-hibernate")
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:   "test-warm-hibernate",
		Clock:     clk,
		Location:  time.UTC,
		Logger:    logger,
		DB:        pool,
		Auth:      authSvc,
		UI:        uiSvc,
		EventBus:  bus,
		Ephemeral: eph,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "hib-settings-op",
		"email":             "hib-settings@example.test",
		"display_name":      "Hibernate Settings",
		"organization_name": "Org Hib",
		"personal_code":     "hib-settings-secret-1234",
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

	// 1. Defaults on GET /api/v3/ui/settings/auto-handoff and GET /api/v3/ui/me.
	getResp, getBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/settings/auto-handoff", nil, opHeaders)
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET settings status=%d body=%s", getResp.StatusCode, string(getBody))
	}
	var settings map[string]any
	if err := json.Unmarshal(getBody, &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings["warm_hibernate_enabled"] != false {
		t.Fatalf("default warm_hibernate_enabled = %v, want false", settings["warm_hibernate_enabled"])
	}
	if settings["warm_hibernate_idle_minutes"] != float64(45) {
		t.Fatalf("default warm_hibernate_idle_minutes = %v, want 45", settings["warm_hibernate_idle_minutes"])
	}
	if settings["warm_hibernate_context_min"] != float64(50000) {
		t.Fatalf("default warm_hibernate_context_min = %v, want 50000", settings["warm_hibernate_context_min"])
	}

	// 2. Out-of-range values rejected with 422.
	badIdleResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/settings/auto-handoff", map[string]any{
		"warm_hibernate_idle_minutes": 9,
	}, opHeaders)
	if badIdleResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("PUT idle_minutes=9 status=%d, want 422", badIdleResp.StatusCode)
	}
	badCtxResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/settings/auto-handoff", map[string]any{
		"warm_hibernate_context_min": 500001,
	}, opHeaders)
	if badCtxResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("PUT context_min=500001 status=%d, want 422", badCtxResp.StatusCode)
	}

	// 3. Valid update persists across both endpoints without altering active auto-handoff threshold.
	putResp, putBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/settings/auto-handoff", map[string]any{
		"warm_hibernate_enabled":           true,
		"warm_hibernate_idle_minutes":      30,
		"warm_hibernate_context_min":       75000,
		"warm_hibernate_fallback_requests": 20,
		"warm_hibernate_fallback_tokens":   250000,
	}, opHeaders)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT valid warm_hibernate status=%d body=%s", putResp.StatusCode, string(putBody))
	}
	if err := json.Unmarshal(putBody, &settings); err != nil {
		t.Fatalf("decode updated settings: %v", err)
	}
	if settings["warm_hibernate_enabled"] != true ||
		settings["warm_hibernate_idle_minutes"] != float64(30) ||
		settings["warm_hibernate_context_min"] != float64(75000) ||
		settings["warm_hibernate_fallback_requests"] != float64(20) ||
		settings["warm_hibernate_fallback_tokens"] != float64(250000) {
		t.Fatalf("unexpected updated settings: %v", settings)
	}

	meResp, meBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/me", nil, opHeaders)
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/me status=%d body=%s", meResp.StatusCode, string(meBody))
	}
	var mePayload map[string]any
	if err := json.Unmarshal(meBody, &mePayload); err != nil {
		t.Fatalf("decode /ui/me: %v", err)
	}
	prefs, _ := mePayload["preferences"].(map[string]any)
	if prefs["warm_hibernate_enabled"] != true ||
		prefs["warm_hibernate_idle_minutes"] != float64(30) ||
		prefs["warm_hibernate_context_min"] != float64(75000) {
		t.Fatalf("unexpected /ui/me preferences: %v", prefs)
	}
}
