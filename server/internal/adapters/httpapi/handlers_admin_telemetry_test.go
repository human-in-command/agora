package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/ports"
)

func TestAdminTelemetryMigration000018Embedded(t *testing.T) {
	t.Parallel()

	raw, err := fs.ReadFile(migrations.FS, "000018_functional_telemetry_feedback.sql")
	if err != nil {
		t.Fatalf("read 000018_functional_telemetry_feedback.sql: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS agent_feedback",
		"CREATE TABLE IF NOT EXISTS arbitration_audit_log",
		"CHECK (category IN ('bug', 'friction', 'missing', 'ux', 'other'))",
		"CHECK (status IN ('open', 'triaged', 'resolved', 'wontfix'))",
		"quota_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb",
		"CREATE INDEX IF NOT EXISTS idx_agent_feedback_status_created_at",
		"CREATE INDEX IF NOT EXISTS idx_agent_feedback_owner_created_at",
		"CREATE INDEX IF NOT EXISTS idx_arbitration_audit_log_owner_created_at",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("migration 000018 missing %q", want)
		}
	}
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Errorf("migration 000018 must not use CONCURRENTLY in SQL: %s", trimmed)
		}
	}
}

func TestAdminTelemetryAuthUnauthenticatedUnit(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test-unit",
		Clock:   clk,
		Logger:  logger,
	})

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v3/feedback"},
		{http.MethodGet, "/api/v3/admin/feedback"},
		{http.MethodPatch, "/api/v3/admin/feedback/1"},
		{http.MethodGet, "/api/v3/admin/telemetry/functional"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		// Without an auth service configured, middleware refuses with 500; with auth, 401.
		if rec.Code < 400 {
			t.Fatalf("%s %s without auth: got status %d, want >= 400", tc.method, tc.path, rec.Code)
		}
	}
}

func TestAdminTelemetryIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	// Verify migration 000018 tables exist.
	for _, tbl := range []string{"agent_feedback", "arbitration_audit_log"} {
		var exists bool
		if err := h.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, tbl).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s missing after migrations (exists=%v err=%v)", tbl, exists, err)
		}
	}

	// Declare an agent session owned by the admin user.
	sid, sessCode, agentID := h.declareSession(t, "telemetry-worker")
	sessHeaders := h.sessionHeaders(sessCode)

	// Create a second non-admin user with a valid interface session cookie.
	var nonAdminID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('member', 'Member User', 'member@example.test', FALSE, 'active', NOW())
		RETURNING id
	`).Scan(&nonAdminID); err != nil {
		t.Fatalf("insert non-admin user: %v", err)
	}
	nonAdminToken := "member-ui-session-token-test"
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES (encode(sha256($1::bytea), 'hex'), $2, NOW(), NOW() + INTERVAL '1 hour')
	`, nonAdminToken, nonAdminID); err != nil {
		t.Fatalf("insert non-admin ui session: %v", err)
	}
	nonAdminHeaders := map[string]string{
		"Cookie":            "odea_interface=" + nonAdminToken,
		"X-Agora-Interface": "1",
	}

	// 1. Non-admin operator AND agent session must receive 403 not_platform_admin on admin endpoints.
	for _, actorCase := range []struct {
		name    string
		headers map[string]string
	}{
		{"non_admin_ui", nonAdminHeaders},
		{"agent_session", sessHeaders},
	} {
		for _, ep := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodGet, "/api/v3/admin/feedback", nil},
			{http.MethodPatch, "/api/v3/admin/feedback/1", map[string]any{"status": "triaged"}},
			{http.MethodGet, "/api/v3/admin/telemetry/functional", nil},
		} {
			resp, raw := rtJSON(t, h.srv, ep.method, ep.path, ep.body, actorCase.headers)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("%s %s %s: status=%d body=%s, want 403", actorCase.name, ep.method, ep.path, resp.StatusCode, string(raw))
			}
			var errEnv struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(raw, &errEnv)
			if errEnv.Error != "not_platform_admin" {
				t.Fatalf("%s %s %s: error=%q, want not_platform_admin", actorCase.name, ep.method, ep.path, errEnv.Error)
			}
		}
	}

	// 2. POST /api/v3/feedback validation errors -> 422 invalid_field.
	for _, bad := range []map[string]any{
		{"category": "invalid", "title": "Bad category"},
		{"category": "bug", "title": "   "},
		{"category": "bug", "title": strings.Repeat("x", 201)},
		{"category": "bug", "title": "Valid", "thread_id": 0},
	} {
		resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/feedback", bad, sessHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("bad feedback %v: status=%d body=%s, want 422", bad, resp.StatusCode, string(raw))
		}
	}

	// 3. POST /api/v3/feedback from agent session -> 201 Created.
	fbResp, fbRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/feedback", map[string]any{
		"category": "friction",
		"title":    "Clarify spawn refusal message",
		"detail":   "The refusal did not list available tools.",
		"command":  "odea spawn",
	}, sessHeaders)
	if fbResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/feedback (session): status=%d body=%s, want 201", fbResp.StatusCode, string(fbRaw))
	}
	var fb1 struct {
		ID          int64  `json:"id"`
		SessionID   *int64 `json:"session_id"`
		ActorHandle string `json:"actor_handle"`
		Category    string `json:"category"`
		Title       string `json:"title"`
		Status      string `json:"status"`
	}
	if err := json.Unmarshal(fbRaw, &fb1); err != nil {
		t.Fatalf("decode feedback 1: %v", err)
	}
	if fb1.ID <= 0 || fb1.SessionID == nil || *fb1.SessionID != sid || fb1.Status != "open" || fb1.Category != "friction" {
		t.Fatalf("unexpected feedback 1: %+v", fb1)
	}

	// Also submit a second feedback from the non-admin UI user.
	fbResp2, fbRaw2 := rtJSON(t, h.srv, http.MethodPost, "/api/v3/feedback", map[string]any{
		"category": "ux",
		"title":    "Add keyboard shortcut hint",
	}, nonAdminHeaders)
	if fbResp2.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/feedback (ui): status=%d body=%s, want 201", fbResp2.StatusCode, string(fbRaw2))
	}

	// 4. GET /api/v3/admin/feedback as platform_admin.
	listResp, listRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/feedback?status=open&limit=50", nil, h.opHeaders)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/admin/feedback: status=%d body=%s", listResp.StatusCode, string(listRaw))
	}
	var listOut struct {
		Count int `json:"count"`
		Items []struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	_ = json.Unmarshal(listRaw, &listOut)
	if listOut.Count != 2 || len(listOut.Items) != 2 {
		t.Fatalf("expected 2 open feedback items, got count=%d len=%d", listOut.Count, len(listOut.Items))
	}

	// 5. PATCH /api/v3/admin/feedback/{id} as platform_admin.
	patchResp, patchRaw := rtJSON(t, h.srv, http.MethodPatch, fmt.Sprintf("/api/v3/admin/feedback/%d", fb1.ID), map[string]any{
		"status":      "triaged",
		"triage_note": "Scheduled for next sprint.",
	}, h.opHeaders)
	if patchResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/v3/admin/feedback/%d: status=%d body=%s", fb1.ID, patchResp.StatusCode, string(patchRaw))
	}
	var patched struct {
		ID         int64  `json:"id"`
		Status     string `json:"status"`
		TriageNote string `json:"triage_note"`
	}
	_ = json.Unmarshal(patchRaw, &patched)
	if patched.Status != "triaged" || patched.TriageNote != "Scheduled for next sprint." {
		t.Fatalf("unexpected patched feedback: %+v", patched)
	}

	// Patch non-existent ID -> 404.
	notFoundResp, _ := rtJSON(t, h.srv, http.MethodPatch, "/api/v3/admin/feedback/999999", map[string]any{"status": "resolved"}, h.opHeaders)
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("PATCH missing feedback: status=%d, want 404", notFoundResp.StatusCode)
	}

	// Verify filtered list now shows 1 open and 1 triaged.
	_, openRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/feedback?status=open", nil, h.opHeaders)
	var openOut struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(openRaw, &openOut)
	if openOut.Count != 1 {
		t.Fatalf("open feedback count = %d, want 1", openOut.Count)
	}

	// 6. Seed handoffs (including a private handoff_note that must never leak), arbitration_audit_log, and connector_incidents.
	const secretHandoffNote = "PRIVATE_HANDOFF_BODY_MUST_NOT_LEAK"
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, handoff_note, requested_at, due_at, done_at, abandoned_at)
		VALUES
			($1, $2, 'done', 'operator', 'owner', $3, $4, NOW() - INTERVAL '120 seconds', NULL, NOW() - INTERVAL '60 seconds', NULL),
			($1, $2, 'abandoned', 'agent', 'telemetry-worker@workstation', $3, $4, NOW() - INTERVAL '30 seconds', NULL, NULL, NOW() - INTERVAL '15 seconds'),
			($1, $2, 'handoff_note', 'operator', 'owner', $3, $4, NOW() - INTERVAL '10 seconds', NOW() + INTERVAL '5 minutes', NULL, NULL)
	`, sid, agentID, h.ownerUserID, secretHandoffNote); err != nil {
		t.Fatalf("seed handoffs: %v", err)
	}

	if _, err := h.pool.Exec(ctx, `
		INSERT INTO arbitration_audit_log (owner_user_id, kind, requested_level, chosen_tool, chosen_model, account_provider, reason, quota_snapshot)
		VALUES
			($1, 'spawn', 'high', 'codex', 'gpt-5', 'openai', 'lowest utilization', '{"remaining_pct": 85}'::jsonb),
			($1, 'credit_failover', 'medium', 'claude-code', 'claude-sonnet', 'anthropic', 'primary exhausted', '{"remaining_pct": 60}'::jsonb)
	`, h.ownerUserID); err != nil {
		t.Fatalf("seed arbitration_audit_log: %v", err)
	}

	if _, err := h.pool.Exec(ctx, `
		INSERT INTO connector_incidents (kind, severity, machine, session_code, tool, message)
		VALUES ('empty_turn', 'warning', 'workstation', $1, 'claude-code', 'sample incident')
	`, sessCode); err != nil {
		t.Fatalf("seed connector_incidents: %v", err)
	}

	// 7. GET /api/v3/admin/telemetry/functional as platform_admin.
	telResp, telRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/telemetry/functional", nil, h.opHeaders)
	if telResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/admin/telemetry/functional: status=%d body=%s", telResp.StatusCode, string(telRaw))
	}
	if strings.Contains(string(telRaw), secretHandoffNote) {
		t.Fatal("functional telemetry leaked private handoff_note body")
	}

	var tel struct {
		Endpoints []struct {
			Route       string  `json:"route"`
			Method      string  `json:"method"`
			Count       int64   `json:"count"`
			OKCount     int64   `json:"ok_count"`
			Err4xx      int64   `json:"err_4xx"`
			Err5xx      int64   `json:"err_5xx"`
			P50Ms       float64 `json:"p50_ms"`
			P95Ms       float64 `json:"p95_ms"`
			TopRefusals []struct {
				Code  string `json:"code"`
				Count int64  `json:"count"`
			} `json:"top_refusals"`
		} `json:"endpoints"`
		Handoffs struct {
			Total          int64            `json:"total"`
			Done           int64            `json:"done"`
			Abandoned      int64            `json:"abandoned"`
			Pending        int64            `json:"pending"`
			AvgCompletionS float64          `json:"avg_completion_s"`
			Recent         []map[string]any `json:"recent"`
		} `json:"handoffs"`
		Arbitration struct {
			Summary struct {
				Total  int64            `json:"total"`
				ByKind []map[string]any `json:"by_kind"`
				ByTool []map[string]any `json:"by_tool"`
			} `json:"summary"`
			Recent []map[string]any `json:"recent"`
		} `json:"arbitration"`
		Feedback struct {
			OpenCount  int64            `json:"open_count"`
			TotalCount int64            `json:"total_count"`
			Recent     []map[string]any `json:"recent"`
		} `json:"feedback"`
		Technical struct {
			ActiveSSEStreams      int64 `json:"active_sse_streams"`
			UITelemetry24h        int64 `json:"ui_telemetry_24h"`
			ConnectorIncidents24h int64 `json:"connector_incidents_24h"`
			DBOK                  bool  `json:"db_ok"`
		} `json:"technical"`
	}
	if err := json.Unmarshal(telRaw, &tel); err != nil {
		t.Fatalf("decode functional telemetry: %v", err)
	}

	// Check endpoints tracking (we sent 2 valid + 4 invalid POST /api/v3/feedback).
	var foundFeedbackEp bool
	for _, ep := range tel.Endpoints {
		if ep.Method == http.MethodPost && ep.Route == "/api/v3/feedback" {
			foundFeedbackEp = true
			if ep.Count != 6 || ep.OKCount != 2 || ep.Err4xx != 4 || ep.Err5xx != 0 {
				t.Fatalf("unexpected POST /api/v3/feedback stats: %+v", ep)
			}
			var sawInvalidField bool
			for _, ref := range ep.TopRefusals {
				if ref.Code == "invalid_field" && ref.Count == 4 {
					sawInvalidField = true
				}
			}
			if !sawInvalidField {
				t.Fatalf("expected invalid_field refusal count 4, got %+v", ep.TopRefusals)
			}
		}
	}
	if !foundFeedbackEp {
		t.Fatalf("POST /api/v3/feedback missing from endpoints: %+v", tel.Endpoints)
	}

	// Check handoffs.
	if tel.Handoffs.Total != 3 || tel.Handoffs.Done != 1 || tel.Handoffs.Abandoned != 1 || tel.Handoffs.Pending != 1 {
		t.Fatalf("unexpected handoffs counts: %+v", tel.Handoffs)
	}
	if tel.Handoffs.AvgCompletionS < 59 || tel.Handoffs.AvgCompletionS > 61 {
		t.Fatalf("avg_completion_s = %v, want ~60", tel.Handoffs.AvgCompletionS)
	}
	if len(tel.Handoffs.Recent) != 3 {
		t.Fatalf("handoffs.recent len = %d, want 3", len(tel.Handoffs.Recent))
	}

	// Check arbitration.
	if tel.Arbitration.Summary.Total != 2 || len(tel.Arbitration.Recent) != 2 || len(tel.Arbitration.Summary.ByKind) != 2 {
		t.Fatalf("unexpected arbitration telemetry: %+v", tel.Arbitration)
	}

	// Check feedback.
	if tel.Feedback.OpenCount != 1 || tel.Feedback.TotalCount != 2 || len(tel.Feedback.Recent) != 2 {
		t.Fatalf("unexpected feedback telemetry: %+v", tel.Feedback)
	}

	// Check technical.
	if !tel.Technical.DBOK || tel.Technical.ConnectorIncidents24h != 1 {
		t.Fatalf("unexpected technical telemetry: %+v", tel.Technical)
	}
}
