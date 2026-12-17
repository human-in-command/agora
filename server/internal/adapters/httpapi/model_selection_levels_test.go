package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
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
		if strings.Contains(c.Name, "odea_interface") {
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
		Tiers   []map[string]any `json:"tiers"`
		Choices []map[string]any `json:"choices"`
	}
	if err := json.Unmarshal(msBody, &ms); err != nil {
		t.Fatalf("unmarshal model-selection: %v", err)
	}
	wantSlugs := map[string]string{"10": "basic", "20": "standard", "30": "advanced", "40": "expert", "50": "max"}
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
	if ms.Levels["20"].Model != "claude-haiku-5-5-high" {
		t.Fatalf("baseline standard winner = %q, want claude-haiku-5-5-high", ms.Levels["20"].Model)
	}

	// 3. PUT /api/v3/ui/model-selection/levels rejects an invalid level rank (422) and non-operator (403).
	badResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"choices": []map[string]any{{"tool": "claude-code", "provider": "anthropic", "rank": 25, "model_id": "claude-haiku-5-5-high"}},
	}, opHeaders)
	if badResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid rank status = %d, want 422", badResp.StatusCode)
	}
	forbResp, _ := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"choices": []map[string]any{{"tool": "claude-code", "provider": "anthropic", "rank": 20, "model_id": "claude-haiku-5-5-high"}},
	}, machHeaders)
	if forbResp.StatusCode != http.StatusForbidden {
		t.Fatalf("machine token PUT levels status = %d, want 403", forbResp.StatusCode)
	}

	// 4. "No model" at standard for (claude-code, anthropic) -> the standard tier switches to gemini.
	putResp, putBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"choices": []map[string]any{
			{"tool": "claude-code", "provider": "anthropic", "rank": 20, "model_id": ""},
		},
	}, opHeaders)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /ui/model-selection/levels status=%d body=%s", putResp.StatusCode, string(putBody))
	}
	if err := json.Unmarshal(putBody, &ms); err != nil {
		t.Fatalf("unmarshal PUT response: %v", err)
	}
	if ms.Levels["20"].Tool != "gemini" {
		t.Fatalf("standard winner after emptying it for anthropic = %s/%s, want gemini", ms.Levels["20"].Tool, ms.Levels["20"].Model)
	}
	if len(ms.Choices) != 1 || ms.Choices[0]["model_id"] != "" || ms.Choices[0]["rank"] != 20.0 {
		t.Fatalf("choices = %+v, want one no-model choice at rank 20", ms.Choices)
	}
	claudeEligible := false
	for _, c := range ms.Levels["20"].Candidates {
		if c["tool"] == "claude-code" && c["eligible"] == true {
			claudeEligible = true
		}
	}
	if claudeEligible {
		t.Fatalf("no claude-code model may stay eligible at standard: %+v", ms.Levels["20"].Candidates)
	}

	// 5. Launch a session at --level standard -> must respect the choice (pick gemini)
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

	// 6. Restore the level (model_id: null) -> claude-haiku-5-5-high wins standard again.
	resetResp, resetBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"choices": []map[string]any{
			{"tool": "claude-code", "provider": "anthropic", "rank": 20, "model_id": nil},
		},
	}, opHeaders)
	if resetResp.StatusCode != http.StatusOK {
		t.Fatalf("reset PUT status=%d body=%s", resetResp.StatusCode, string(resetBody))
	}
	if err := json.Unmarshal(resetBody, &ms); err != nil {
		t.Fatalf("unmarshal reset response: %v", err)
	}
	if len(ms.Choices) != 0 || ms.Levels["20"].Model != "claude-haiku-5-5-high" {
		t.Fatalf("after reset: choices=%d model=%q, want 0 and claude-haiku-5-5-high", len(ms.Choices), ms.Levels["20"].Model)
	}
	// A legacy rank-0 row on a model whose catalog default covers standard is
	// deleted by a restore on that level.
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_level_overrides (owner_user_id, tool, provider, model_id, rank, updated_at)
		VALUES (1, 'gemini', 'google', 'gemini-4-hydrogen-medium', 0, $1)
	`, clk.now); err != nil {
		t.Fatalf("seed legacy rank-0 row: %v", err)
	}
	legacyResetResp, legacyResetBody := rtJSON(t, srv, http.MethodPut, "/api/v3/ui/model-selection/levels", map[string]any{
		"choices": []map[string]any{{"tool": "gemini", "provider": "google", "rank": 20, "model_id": nil}},
	}, opHeaders)
	if legacyResetResp.StatusCode != http.StatusOK {
		t.Fatalf("legacy reset PUT status=%d body=%s", legacyResetResp.StatusCode, string(legacyResetBody))
	}
	var legacyRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_level_overrides WHERE owner_user_id = 1 AND provider = 'google' AND rank = 0`).Scan(&legacyRows); err != nil {
		t.Fatalf("count legacy rank-0 rows: %v", err)
	}
	if legacyRows != 0 {
		t.Fatalf("legacy rank-0 rows remaining = %d, want 0", legacyRows)
	}

	// 7. GET /api/v3/ui/model-selection/panel: operators only, the model really picked,
	// the launches really started and the completed handoffs.
	if resp, _ := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/model-selection/panel", nil, machHeaders); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("machine token GET panel status = %d, want 403", resp.StatusCode)
	}
	var agentID, predID, succID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		SELECT id, 'panel-agent', 'claude-code', 'sample' FROM machines WHERE name = 'workstation-levels'
		RETURNING id
	`).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	seedSession := func(code, role, effort string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, role, model, reasoning, started_at, last_seen_at)
			VALUES ($1, $2, 'claude', 'push', $3, 'claude-opus-5-5', $4, $5, $5) RETURNING id
		`, agentID, code, role, effort, clk.now).Scan(&id); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return id
	}
	predID = seedSession("pan01", "Before", "medium")
	succID = seedSession("pan02", "After", "high")
	var launchActionID int64
	if err := pool.QueryRow(ctx, `
		SELECT max(id) FROM actions WHERE type = 'agora/host.session.spawn'
	`).Scan(&launchActionID); err != nil {
		t.Fatalf("find launch action: %v", err)
	}
	// Attach through the production write path: it records the session id on
	// the action and the spawn golden source (action id, requested level) on
	// the session, which the panel now reads.
	if attached, err := orchRepo.AttachSessionToSpawnAction(ctx, launchActionID, succID); err != nil || !attached {
		t.Fatalf("attach launched session: attached=%v err=%v", attached, err)
	}
	if err := pool.QueryRow(ctx, `
		UPDATE actions SET state = 'done', finished_at = $1,
		       parameters = parameters || '{"level_fallback": {"requested": "standard", "obtained": "expert"}}'
		WHERE id = $2
		RETURNING origin_thread_id
	`, clk.now, launchActionID).Scan(&threadID); err != nil {
		t.Fatalf("complete launch: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')
	`, threadID, agentID, succID); err != nil {
		t.Fatalf("seed participant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, trigger_kind,
		                      successor_session_id, handoff_note, requested_at, done_at)
		VALUES ($1, $2, 'done', 'operator', 'operator@agora', 'auto', $3, 'sample note', $4, $4)
	`, predID, agentID, succID, clk.now); err != nil {
		t.Fatalf("seed handoff: %v", err)
	}

	type panelModel struct {
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	var panel struct {
		Levels []struct {
			Rank   int         `json:"rank"`
			Reason string      `json:"reason"`
			Chosen *panelModel `json:"chosen"`
		} `json:"levels"`
		Accounts []map[string]any `json:"accounts"`
		Launches []struct {
			Name           string `json:"name"`
			Level          string `json:"level"`
			RequestedLevel string `json:"requested_level"`
			Fallback       bool   `json:"fallback"`
			ThreadID       int64  `json:"thread_id"`
			SessionID      int64  `json:"session_id"`
		} `json:"launches"`
		Handoffs []struct {
			Name     string     `json:"name"`
			Trigger  string     `json:"trigger"`
			From     panelModel `json:"from"`
			To       panelModel `json:"to"`
			ThreadID int64      `json:"thread_id"`
		} `json:"handoffs"`
		Sessions []struct {
			Code           string `json:"code"`
			Level          string `json:"level"`
			RequestedLevel string `json:"requested_level"`
		} `json:"sessions"`
	}
	panelResp, panelBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/model-selection/panel", nil, opHeaders)
	if panelResp.StatusCode != http.StatusOK {
		t.Fatalf("GET panel status=%d body=%s", panelResp.StatusCode, string(panelBody))
	}
	if err := json.Unmarshal(panelBody, &panel); err != nil {
		t.Fatalf("unmarshal panel: %v", err)
	}
	if len(panel.Levels) != 5 || panel.Levels[3].Chosen == nil || panel.Levels[3].Chosen.Effort != "high" {
		t.Fatalf("panel levels = %+v, want 5 with expert at high effort", panel.Levels)
	}
	if len(panel.Accounts) != 2 {
		t.Fatalf("panel accounts = %+v, want the 2 measured ones", panel.Accounts)
	}
	if len(panel.Launches) != 1 || panel.Launches[0].Name != "After" || panel.Launches[0].Level != "standard" || panel.Launches[0].RequestedLevel != "standard" ||
		!panel.Launches[0].Fallback || panel.Launches[0].ThreadID != threadID || panel.Launches[0].SessionID != succID {
		t.Fatalf("panel launches = %+v", panel.Launches)
	}
	if len(panel.Handoffs) != 1 || panel.Handoffs[0].Name != "After" || panel.Handoffs[0].Trigger != "auto" ||
		panel.Handoffs[0].From.Effort != "medium" || panel.Handoffs[0].To.Effort != "high" || panel.Handoffs[0].ThreadID != threadID {
		t.Fatalf("panel handoffs = %+v", panel.Handoffs)
	}
	levels := map[string]string{}
	for _, s := range panel.Sessions {
		levels[s.Code] = s.Level
		if s.Code == "pan02" && s.RequestedLevel != "standard" {
			t.Errorf("session requested_level = %q, want standard", s.RequestedLevel)
		}
	}
	if levels["pan01"] != "advanced" || levels["pan02"] != "expert" {
		t.Fatalf("panel session levels = %v, want pan01 advanced and pan02 expert", levels)
	}

	// 8. POST /api/v3/ui/threads/{id}/launch accepts `level`, picks the requested
	// tier model (expert -> gemini-4-neon-xhigh, never downgraded to standard),
	// persists level in spawn action parameters, and refuses level + explicit model.
	uiPath := fmt.Sprintf("/api/v3/ui/threads/%d/launch", threadID)
	uiExpertResp, uiExpertBody := rtJSON(t, srv, http.MethodPost, uiPath, map[string]any{
		"machine": "workstation-levels",
		"tool":    "gemini",
		"level":   "expert",
		"role":    "ui-expert-check",
	}, opHeaders)
	if uiExpertResp.StatusCode != http.StatusCreated {
		t.Fatalf("UI launch with level=expert status=%d body=%s", uiExpertResp.StatusCode, string(uiExpertBody))
	}
	var uiExpertOut struct {
		ActionID int64 `json:"action_id"`
	}
	if err := json.Unmarshal(uiExpertBody, &uiExpertOut); err != nil || uiExpertOut.ActionID == 0 {
		t.Fatalf("unmarshal UI launch response: err=%v body=%s", err, string(uiExpertBody))
	}
	var actLevel, actModel string
	if err := pool.QueryRow(ctx, `
		SELECT COALESCE(parameters->>'level', ''), COALESCE(parameters->>'model', '')
		FROM actions WHERE id = $1
	`, uiExpertOut.ActionID).Scan(&actLevel, &actModel); err != nil {
		t.Fatalf("query UI launch action %d: %v", uiExpertOut.ActionID, err)
	}
	if actLevel != "expert" || actModel != "gemini-4-neon-xhigh" {
		t.Fatalf("UI launch action params: level=%q model=%q, want expert / gemini-4-neon-xhigh", actLevel, actModel)
	}
	uiConflictResp, uiConflictBody := rtJSON(t, srv, http.MethodPost, uiPath, map[string]any{
		"machine": "workstation-levels",
		"tool":    "gemini",
		"level":   "expert",
		"model":   "gemini-4-neon-xhigh",
		"role":    "ui-conflict-check",
	}, opHeaders)
	if uiConflictResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("UI launch with level+model status=%d body=%s, want 422", uiConflictResp.StatusCode, string(uiConflictBody))
	}

	// Ensure unused import guard.
	_ = domain.StandardRank
}
