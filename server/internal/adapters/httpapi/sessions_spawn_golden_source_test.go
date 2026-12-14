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

// TestSpawnGoldenSourceLevelPropagationPG17 drives the real spawn and handoff
// flows end to end: a launch at --level advanced records the golden source on
// the session row, a handoff without a level inherits it, a handoff with an
// explicit --level overrides it, and both read surfaces (the model-selection
// panel and the sessions list) serve the recorded level.
func TestSpawnGoldenSourceLevelPropagationPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-golden")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-golden")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-golden",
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

	// Setup owner, machine, installations and quotas (same shape as the
	// model-selection levels test, so arbitration has measured candidates).
	setupResp, _ := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org Golden",
		"personal_code":     "golden-secret-code-9999",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d", setupResp.StatusCode)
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

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation-golden",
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

	// startSpawnedSession plays the connector side of one spawn: claim the
	// action, report it done with a session key, then declare the session so
	// the attach (and any handoff completion) runs. Returns the session id.
	startSpawnedSession := func(actionID int64, sessionKey string) int64 {
		t.Helper()
		claimResp, claimBody := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=0", nil, machHeaders)
		if claimResp.StatusCode != http.StatusOK {
			t.Fatalf("claim actions status=%d body=%s", claimResp.StatusCode, string(claimBody))
		}
		resResp, resBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", actionID), map[string]any{
			"status": "done",
			"detail": "job " + sessionKey,
			"data":   map[string]any{"session_key": sessionKey, "job": sessionKey},
		}, machHeaders)
		if resResp.StatusCode != http.StatusOK {
			t.Fatalf("action result %d status=%d body=%s", actionID, resResp.StatusCode, string(resBody))
		}
		var tool string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(parameters->>'tool', '') FROM actions WHERE id = $1`, actionID).Scan(&tool); err != nil {
			t.Fatalf("read action %d tool: %v", actionID, err)
		}
		if tool == "" {
			tool = "gemini"
		}
		declResp, declBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
			"agent_type":  tool,
			"adapter":     tool,
			"name":        "golden-" + tool,
			"repo":        "agora",
			"session_key": sessionKey,
			"action_id":   actionID,
			"wake_mode":   "push",
		}, machHeaders)
		if declResp.StatusCode != http.StatusOK {
			t.Fatalf("declare session %s status=%d body=%s", sessionKey, declResp.StatusCode, string(declBody))
		}
		var declOut struct {
			SessionID int64 `json:"session_id"`
		}
		_ = json.Unmarshal(declBody, &declOut)
		if declOut.SessionID <= 0 {
			t.Fatalf("declare session %s returned no session id: %s", sessionKey, string(declBody))
		}
		return declOut.SessionID
	}

	// handoffAction deposits a handoff note for predecessorID and returns the
	// successor spawn action id the deposit created.
	handoffAction := func(predecessorID int64, note string) int64 {
		t.Helper()
		headers := map[string]string{
			"X-Agora-Token":   tokOut.Token,
			"X-Agora-Session": fmt.Sprintf("%d", predecessorID),
		}
		depResp, depBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoff-note", predecessorID), map[string]any{
			"note": note,
		}, headers)
		if depResp.StatusCode != http.StatusOK {
			t.Fatalf("deposit handoff note for %d status=%d body=%s", predecessorID, depResp.StatusCode, string(depBody))
		}
		var actionID *int64
		if err := pool.QueryRow(ctx, `
			SELECT action_id FROM handoffs WHERE session_id = $1 ORDER BY id DESC LIMIT 1
		`, predecessorID).Scan(&actionID); err != nil {
			t.Fatalf("read handoff action for %d: %v", predecessorID, err)
		}
		if actionID == nil || *actionID <= 0 {
			t.Fatalf("handoff for %d created no launch action", predecessorID)
		}
		return *actionID
	}

	checkGolden := func(sessionID, wantActionID int64, wantLevel string) {
		t.Helper()
		var gotAction *int64
		var params []byte
		if err := pool.QueryRow(ctx, `
			SELECT s.spawn_action_id, a.parameters
			FROM sessions s
			LEFT JOIN actions a ON a.id = s.spawn_action_id
			WHERE s.id = $1
		`, sessionID).Scan(&gotAction, &params); err != nil {
			t.Fatalf("read session %d golden source: %v", sessionID, err)
		}
		if gotAction == nil || *gotAction != wantActionID {
			t.Fatalf("session %d spawn_action_id = %v, want %d", sessionID, gotAction, wantActionID)
		}
		if gotLevel := domain.ParseActionLaunchLevel(params); gotLevel != wantLevel {
			t.Fatalf("session %d spawn action level = %q, want %q", sessionID, gotLevel, wantLevel)
		}
	}

	// 1. Spawn at --level advanced: the session row records spawn_action_id
	// pointing at the action carrying the requested level.
	launchResp, launchBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine": "workstation-golden",
		"tool":    "gemini",
		"level":   "advanced",
		"role":    "golden-pred",
		"new_thread": map[string]any{
			"subject": "Golden source propagation",
		},
	}, opHeaders)
	if launchResp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status=%d body=%s", launchResp.StatusCode, string(launchBody))
	}
	var launchOut struct {
		ActionID int64 `json:"action_id"`
	}
	_ = json.Unmarshal(launchBody, &launchOut)
	if launchOut.ActionID <= 0 {
		t.Fatalf("launch returned no action id: %s", string(launchBody))
	}
	predID := startSpawnedSession(launchOut.ActionID, "golden-s1-key")
	checkGolden(predID, launchOut.ActionID, "advanced")

	// 2. Handoff without a level: the successor spawn action inherits the
	// predecessor's requested level and the successor points to it via spawn_action_id.
	h1Resp, h1Body := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoffs", predID), map[string]any{
		"reason": "golden source inheritance check",
	}, map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", predID),
	})
	if h1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("request handoff status=%d body=%s", h1Resp.StatusCode, string(h1Body))
	}
	succ1Action := handoffAction(predID, "## In progress\nGolden source successor brief.\n## Next steps\nConfirm the level survived the handoff.")
	succ1ID := startSpawnedSession(succ1Action, "golden-s2-key")
	checkGolden(succ1ID, succ1Action, "advanced")

	// 3. Handoff with an explicit --level basic: the explicit level overrides
	// the inherited one.
	h2Resp, h2Body := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoffs", succ1ID), map[string]any{
		"level":  "basic",
		"reason": "golden source override check",
	}, map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", succ1ID),
	})
	if h2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("request leveled handoff status=%d body=%s", h2Resp.StatusCode, string(h2Body))
	}
	succ2Action := handoffAction(succ1ID, "## In progress\nDowngraded successor brief.\n## Next steps\nConfirm the explicit level won.")
	succ2ID := startSpawnedSession(succ2Action, "golden-s3-key")
	checkGolden(succ2ID, succ2Action, "basic")

	// 4. The model-selection panel serves the recorded levels.
	codeOf := func(sessionID int64) string {
		t.Helper()
		var code string
		if err := pool.QueryRow(ctx, `SELECT code FROM sessions WHERE id = $1`, sessionID).Scan(&code); err != nil {
			t.Fatalf("read session %d code: %v", sessionID, err)
		}
		return code
	}
	panelResp, panelBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/model-selection/panel", nil, opHeaders)
	if panelResp.StatusCode != http.StatusOK {
		t.Fatalf("GET panel status=%d body=%s", panelResp.StatusCode, string(panelBody))
	}
	var panel struct {
		Sessions []struct {
			Code           string `json:"code"`
			RequestedLevel string `json:"requested_level"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(panelBody, &panel); err != nil {
		t.Fatalf("unmarshal panel: %v", err)
	}
	panelLevels := map[string]string{}
	for _, s := range panel.Sessions {
		panelLevels[s.Code] = s.RequestedLevel
	}
	if got := panelLevels[codeOf(succ1ID)]; got != "advanced" {
		t.Fatalf("panel successor requested_level = %q, want advanced (all=%v)", got, panelLevels)
	}
	if got := panelLevels[codeOf(succ2ID)]; got != "basic" {
		t.Fatalf("panel downgraded successor requested_level = %q, want basic (all=%v)", got, panelLevels)
	}

	// 5. The sessions lists serve the recorded levels too.
	uiSessResp, uiSessBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/sessions", nil, opHeaders)
	if uiSessResp.StatusCode != http.StatusOK {
		t.Fatalf("GET ui sessions status=%d body=%s", uiSessResp.StatusCode, string(uiSessBody))
	}
	var uiSessions struct {
		Sessions []struct {
			ID             int64   `json:"id"`
			RequestedLevel *string `json:"requested_level"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(uiSessBody, &uiSessions); err != nil {
		t.Fatalf("unmarshal ui sessions: %v", err)
	}
	uiLevels := map[int64]string{}
	for _, s := range uiSessions.Sessions {
		if s.RequestedLevel != nil {
			uiLevels[s.ID] = *s.RequestedLevel
		}
	}
	if got := uiLevels[succ1ID]; got != "advanced" {
		t.Fatalf("ui sessions successor requested_level = %q, want advanced (all=%v)", got, uiLevels)
	}
	if got := uiLevels[succ2ID]; got != "basic" {
		t.Fatalf("ui sessions downgraded successor requested_level = %q, want basic (all=%v)", got, uiLevels)
	}

	plainResp, plainBody := rtJSON(t, srv, http.MethodGet, "/api/v3/sessions", nil, opHeaders)
	if plainResp.StatusCode != http.StatusOK {
		t.Fatalf("GET sessions status=%d body=%s", plainResp.StatusCode, string(plainBody))
	}
	if !containsSessionID(plainBody, succ2ID) {
		t.Fatalf("GET sessions does not list successor %d: %s", succ2ID, string(plainBody))
	}
}

func containsSessionID(body []byte, sessionID int64) bool {
	var listing struct {
		Sessions []struct {
			ID int64 `json:"id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(body, &listing); err != nil {
		return false
	}
	for _, s := range listing.Sessions {
		if s.ID == sessionID {
			return true
		}
	}
	return false
}
