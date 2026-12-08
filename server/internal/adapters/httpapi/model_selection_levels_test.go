package httpapi_test

import (
	"context"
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
	"agora/server/internal/domain"
)

func TestModelSelectionLevelsOverridesAndAuditPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-levels")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-levels")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-levels",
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

	// 1. Setup owner user and enroll machine with claude-code + gemini.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org Levels",
		"personal_code":     "owner-secret-code-9999",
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

	// Verify migration 000019 created user_level_overrides with expected CHECK constraint.
	var tblName string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.user_level_overrides')::text`).Scan(&tblName); err != nil || tblName != "user_level_overrides" {
		t.Fatalf("user_level_overrides table missing: tbl=%q err=%v", tblName, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_level_overrides (owner_user_id, tool, model_id, rank) VALUES (1, 'gemini', 'bad', 15)`); err == nil {
		t.Fatal("expected CHECK constraint failure for rank=15")
	}

	// Enroll machine and report installations + quotas.
	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation-levels",
		"account": "owner",
		"kind":    "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", enrResp.StatusCode, string(enrBody))
	}
	var enrOut struct {
		UserCode   string `json:"user_code"`
		DeviceCode string `json:"device_code"`
	}
	_ = json.Unmarshal(enrBody, &enrOut)
	appResp, appBody := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, opHeaders)
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", appResp.StatusCode, string(appBody))
	}
	_, tokBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{
		"device_code": enrOut.DeviceCode,
	}, nil)
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(tokBody, &tokOut)
	machHeaders := map[string]string{"X-Agora-Token": tokOut.Token}

	instResp, instBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool":     "claude-code",
				"version":  "2.1.0",
				"provider": "anthropic",
				"capabilities": map[string]any{
					"models": []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "claude-fable-5-2"},
				},
			},
			{
				"tool":     "gemini",
				"version":  "1.5.0",
				"provider": "google",
				"capabilities": map[string]any{
					"models": []string{"gemini-4-hydrogen-medium", "gemini-4-neon-medium", "gemini-4-neon-high", "gemini-4-neon-xhigh"},
				},
			},
		},
	}, machHeaders)
	if instResp.StatusCode != http.StatusOK {
		t.Fatalf("put installations status=%d body=%s", instResp.StatusCode, string(instBody))
	}

	u15, u40 := 15.0, 40.0
	resetsAt := clk.now.Add(3 * time.Hour).UTC().Format(time.RFC3339)
	qResp, qBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/quotas", map[string]any{
		"quotas": []map[string]any{
			{"provider": "anthropic", "scope": "", "window_name": "5h", "utilization": u15, "resets_at": resetsAt},
			{"provider": "google", "scope": "gemini", "window_name": "5h", "utilization": u40, "resets_at": resetsAt},
		},
	}, machHeaders)
	if qResp.StatusCode != http.StatusOK {
		t.Fatalf("put quotas status=%d body=%s", qResp.StatusCode, string(qBody))
	}

	// 2. GET /api/v3/ui/model-selection returns canonical slugs + candidates + tiers array.
	msResp, msBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/model-selection", nil, opHeaders)
	if msResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/model-selection status=%d body=%s", msResp.StatusCode, string(msBody))
	}
	var ms struct {
		Levels map[string]struct {
			Rank       int              `json:"rank"`
			Slug       string           `json:"slug"`
			Tool       string           `json:"tool"`
			Model      string           `json:"model"`
			Candidates []map[string]any `json:"candidates"`
		} `json:"levels"`
		Tiers     []map[string]any `json:"tiers"`
		Overrides []map[string]any `json:"overrides"`
	}
	if err := json.Unmarshal(msBody, &ms); err != nil {
		t.Fatalf("unmarshal model-selection: %v", err)
	}
	wantSlugs := map[string]string{"10": "fast", "20": "standard", "30": "advanced", "40": "expert", "50": "max"}
	for k, wantSlug := range wantSlugs {
		lv, ok := ms.Levels[k]
		if !ok {
			t.Fatalf("missing level %s", k)
		}
		if lv.Slug != wantSlug {
			t.Fatalf("level %s slug = %q, want %q", k, lv.Slug, wantSlug)
		}
		if len(lv.Candidates) == 0 {
			t.Fatalf("level %s expected non-empty candidates", k)
		}
	}
	if len(ms.Tiers) != 5 {
		t.Fatalf("tiers len = %d, want 5", len(ms.Tiers))
	}
	if ms.Levels["20"].Model != "claude-sonnet-5-5" {
		t.Fatalf("baseline standard winner = %q, want claude-sonnet-5-5", ms.Levels["20"].Model)
	}

	// 3. PUT /api/v3/ui/model-selection/levels rejects invalid rank (422) and non-operator (403).
	badResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"overrides": []map[string]any{{"tool": "claude-code", "model_id": "claude-sonnet-5-5", "rank": 25}},
	}, opHeaders)
	if badResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid rank status = %d, want 422", badResp.StatusCode)
	}
	forbResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"overrides": []map[string]any{{"tool": "claude-code", "model_id": "claude-sonnet-5-5", "rank": 0}},
	}, machHeaders)
	if forbResp.StatusCode != http.StatusForbidden {
		t.Fatalf("machine token PUT levels status = %d, want 403", forbResp.StatusCode)
	}

	// 4. Disable claude-sonnet-5-5 (rank 0) -> standard tier switches to gemini-4-neon-medium!
	putResp, putBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"overrides": []map[string]any{
			{"tool": "claude-code", "model_id": "claude-sonnet-5-5", "rank": 0},
		},
	}, opHeaders)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /ui/model-selection/levels status=%d body=%s", putResp.StatusCode, string(putBody))
	}
	if err := json.Unmarshal(putBody, &ms); err != nil {
		t.Fatalf("unmarshal PUT response: %v", err)
	}
	if ms.Levels["20"].Tool != "gemini" {
		t.Fatalf("standard winner after disabling claude-sonnet-5-5 = %s/%s, want gemini", ms.Levels["20"].Tool, ms.Levels["20"].Model)
	}
	if len(ms.Overrides) != 1 {
		t.Fatalf("overrides len = %d, want 1", len(ms.Overrides))
	}
	foundDisabled := false
	for _, c := range ms.Levels["20"].Candidates {
		if c["tool"] == "claude-code" && c["model_id"] == "claude-sonnet-5-5" && c["reason"] == "disabled" {
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("expected disabled reason for claude-sonnet-5-5 in standard candidates: %+v", ms.Levels["20"].Candidates)
	}

	// 5. Launch a session at --level standard -> must respect override (pick gemini)
	// and record a row in arbitration_audit_log!
	launchResp, launchBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine": "workstation-levels",
		"level":   "standard",
		"role":    "override-check",
		"new_thread": map[string]any{
			"subject": "Override arbitration test",
		},
	}, opHeaders)
	if launchResp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status=%d body=%s", launchResp.StatusCode, string(launchBody))
	}

	var auditKind, auditLevel, auditTool, auditModel, auditReason string
	if err := pool.QueryRow(ctx, `
		SELECT kind, requested_level, chosen_tool, chosen_model, reason
		FROM arbitration_audit_log
		ORDER BY id DESC
		LIMIT 1
	`).Scan(&auditKind, &auditLevel, &auditTool, &auditModel, &auditReason); err != nil {
		t.Fatalf("query arbitration_audit_log: %v", err)
	}
	if auditKind != "spawn" || auditLevel != "standard" || auditTool != "gemini" || auditReason != "best_quota" {
		t.Fatalf("unexpected arbitration_audit_log row: kind=%q level=%q tool=%q model=%q reason=%q", auditKind, auditLevel, auditTool, auditModel, auditReason)
	}

	// 6. Reset override (rank: null) -> claude-sonnet-5-5 wins standard again.
	resetResp, resetBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"overrides": []map[string]any{
			{"tool": "claude-code", "model_id": "claude-sonnet-5-5", "rank": nil},
		},
	}, opHeaders)
	if resetResp.StatusCode != http.StatusOK {
		t.Fatalf("reset PUT status=%d body=%s", resetResp.StatusCode, string(resetBody))
	}
	if err := json.Unmarshal(resetBody, &ms); err != nil {
		t.Fatalf("unmarshal reset response: %v", err)
	}
	if len(ms.Overrides) != 0 || ms.Levels["20"].Model != "claude-sonnet-5-5" {
		t.Fatalf("after reset: overrides=%d model=%q, want 0 and claude-sonnet-5-5", len(ms.Overrides), ms.Levels["20"].Model)
	}

	// Ensure unused import guard.
	_ = domain.StandardRank
}
