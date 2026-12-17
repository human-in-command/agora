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

func TestLot2DArbitrationFailoverAndSpawnHygienePG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-2d")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-2d")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-2d",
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

	// 1. Setup owner user and enroll machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org One",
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

	var ownerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("lookup owner user id: %v", err)
	}

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "host-one",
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

	var machineID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'host-one'`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("lookup machine id: %v", err)
	}

	// Declare an agent session on host-one.
	declResp, declBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "claude-code",
		"name":        "dev-agent",
		"repo":        "demo",
		"adapter":     "claude-code",
		"session_key": "sess-key-1",
	}, machHeaders)
	if declResp.StatusCode != http.StatusCreated && declResp.StatusCode != http.StatusOK {
		t.Fatalf("declare session status=%d body=%s", declResp.StatusCode, string(declBody))
	}
	var declOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declBody, &declOut)
	agentHeaders := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", declOut.SessionID),
	}

	// --- Deliverable 3: auto_successor_threshold IS NULL -> default 300,000 ---
	t.Run("AutoSuccessorThresholdNullDefaultsTo300k", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `UPDATE users SET auto_successor = TRUE, auto_successor_threshold = NULL WHERE id = $1`, ownerUserID); err != nil {
			t.Fatalf("set auto_successor_threshold NULL: %v", err)
		}
		cfg, err := orchRepo.GetUserAutoSuccessorConfig(ctx, ownerUserID)
		if err != nil {
			t.Fatalf("GetUserAutoSuccessorConfig: %v", err)
		}
		if !cfg.Enabled || cfg.Threshold != domain.DefaultAutoSuccessorThreshold {
			t.Fatalf("GetUserAutoSuccessorConfig = %+v, want Enabled=true Threshold=%d", cfg, domain.DefaultAutoSuccessorThreshold)
		}

		meResp, meBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/me", nil, opHeaders)
		if meResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/me status=%d body=%s", meResp.StatusCode, string(meBody))
		}
		var meOut struct {
			Preferences struct {
				AutoSuccessorThreshold float64 `json:"auto_successor_threshold"`
			} `json:"preferences"`
		}
		_ = json.Unmarshal(meBody, &meOut)
		if int(meOut.Preferences.AutoSuccessorThreshold) != domain.DefaultAutoSuccessorThreshold {
			t.Fatalf("GET /ui/me auto_successor_threshold = %v, want %d", meOut.Preferences.AutoSuccessorThreshold, domain.DefaultAutoSuccessorThreshold)
		}

		setResp, setBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/settings/auto-handoff", nil, opHeaders)
		if setResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/settings/auto-handoff status=%d body=%s", setResp.StatusCode, string(setBody))
		}
		var setOut struct {
			Threshold float64 `json:"threshold"`
		}
		_ = json.Unmarshal(setBody, &setOut)
		if int(setOut.Threshold) != domain.DefaultAutoSuccessorThreshold {
			t.Fatalf("GET /ui/settings/auto-handoff threshold = %v, want %d", setOut.Threshold, domain.DefaultAutoSuccessorThreshold)
		}
	})

	// --- Deliverable 6: No synthetic "gemini" install fallback + detected tool consent + repo approval + connector wire ---
	t.Run("SpawnConsentRepoApprovalAndConnectorWire", func(t *testing.T) {
		// 6a. Spawning with no tool and no installations must NOT create a synthetic "gemini" installation.
		resp, raw := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine": "host-one",
			"role":    "no-install",
		}, opHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("launch with no installations status=%d, want 422: %s", resp.StatusCode, string(raw))
		}
		var synthCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM installations WHERE machine_id = $1`, machineID).Scan(&synthCount); err != nil {
			t.Fatalf("count installations: %v", err)
		}
		if synthCount != 0 {
			t.Fatalf("expected 0 synthetic installations, got %d", synthCount)
		}

		// 6b. Declare claude-code (detected) and gemini (confirmed).
		resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
			"installations": []map[string]any{
				{
					"tool":     "claude-code",
					"provider": "anthropic",
					"capabilities": map[string]any{
						"state": "detected",
						"repositories": []map[string]any{
							{"name": "demo", "path": "/srv/work/demo", "source": "root"},
						},
					},
				},
				{
					"tool":     "gemini",
					"provider": "google",
					"capabilities": map[string]any{
						"state": "confirmed",
					},
				},
			},
		}, machHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put installations status=%d body=%s", resp.StatusCode, string(raw))
		}

		// Detected claude-code must NOT be spawnable: the owner's decision
		// refuses it, with the tool, the machine and the gesture.
		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine": "host-one",
			"tool":    "claude-code",
			"repo":    "demo",
			"role":    "blocked-detected",
		}, opHeaders)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("detected tool spawn status=%d, want 409: %s", resp.StatusCode, string(raw))
		}
		var detectedResp struct {
			Error    string `json:"error"`
			Why      string `json:"why"`
			WhatToDo string `json:"what_to_do"`
		}
		_ = json.Unmarshal(raw, &detectedResp)
		if detectedResp.Error != "tool_to_confirm" {
			t.Fatalf("detected tool spawn error=%q, want tool_to_confirm", detectedResp.Error)
		}
		if !strings.Contains(detectedResp.Why, "claude-code") || !strings.Contains(detectedResp.Why, "host-one") {
			t.Fatalf("detected tool spawn why=%q, want the tool and the machine", detectedResp.Why)
		}
		if !strings.Contains(detectedResp.WhatToDo, "Machines") || !strings.Contains(detectedResp.WhatToDo, "Use") {
			t.Fatalf("detected tool spawn what_to_do=%q, want the Machines page and the Use gesture", detectedResp.WhatToDo)
		}

		// Confirm claude-code tool, but leave /srv/work/demo unapproved.
		resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
			"tools": map[string]string{"claude-code": "confirmed"},
		}, machHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("confirm claude-code status=%d body=%s", resp.StatusCode, string(raw))
		}

		// Human spawn in unapproved repo -> 409 repository_needs_approval (and no orphan thread created).
		var threadsBefore int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM threads`).Scan(&threadsBefore)
		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine":    "host-one",
			"tool":       "claude-code",
			"repository": "demo",
			"role":       "Review Worker",
			"new_thread": map[string]any{"subject": "Unapproved repo thread"},
		}, opHeaders)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), "repository_needs_approval") {
			t.Fatalf("human unapproved repo status=%d body=%s, want 409 repository_needs_approval", resp.StatusCode, string(raw))
		}
		var threadsAfter int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM threads`).Scan(&threadsAfter)
		if threadsAfter != threadsBefore {
			t.Fatalf("unapproved repo refusal left orphan thread: before=%d after=%d", threadsBefore, threadsAfter)
		}

		// Agent spawn in unapproved repo -> 403 repository_not_approved.
		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine":    "host-one",
			"tool":       "claude-code",
			"repository": "demo",
			"role":       "Agent Worker",
			"because":    "test",
		}, agentHeaders)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(raw), "repository_not_approved") {
			t.Fatalf("agent unapproved repo status=%d body=%s, want 403 repository_not_approved", resp.StatusCode, string(raw))
		}

		// Approve /srv/work/demo via choices, then spawn with BOTH repository + folder + brief.
		resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
			"repositories": map[string]string{"/srv/work/demo": "confirmed"},
		}, machHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("approve repo status=%d body=%s", resp.StatusCode, string(raw))
		}

		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine":    "host-one",
			"tool":       "claude-code",
			"repository": "demo",
			"folder":     "/srv/work/demo",
			"role":       "Review Worker!",
			"brief":      "Inspect the diff carefully.",
			"new_thread": map[string]any{"subject": "Approved Spawn Thread"},
		}, opHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("approved repo spawn status=%d body=%s", resp.StatusCode, string(raw))
		}
		var launchOut struct {
			ActionID int64 `json:"action_id"`
			ThreadID int64 `json:"thread_id"`
		}
		_ = json.Unmarshal(raw, &launchOut)

		// Claim via GET /api/v3/connector/actions -> verify mutual exclusion, wrapped instruction, slugified name.
		actResp, actBody := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=0", nil, machHeaders)
		if actResp.StatusCode != http.StatusOK {
			t.Fatalf("connector actions status=%d body=%s", actResp.StatusCode, string(actBody))
		}
		var actOut struct {
			Actions []struct {
				ID         int64          `json:"id"`
				Parameters map[string]any `json:"parameters"`
			} `json:"actions"`
		}
		_ = json.Unmarshal(actBody, &actOut)
		if len(actOut.Actions) != 1 || actOut.Actions[0].ID != launchOut.ActionID {
			t.Fatalf("unexpected claimed actions: %s", string(actBody))
		}
		cp := actOut.Actions[0].Parameters
		if cp["folder"] != "/srv/work/demo" {
			t.Fatalf("connector params.folder = %v, want /srv/work/demo", cp["folder"])
		}
		if _, hasRepo := cp["repository"]; hasRepo {
			t.Fatalf("connector params must omit repository when folder is set: %v", cp)
		}
		wantName := fmt.Sprintf("odea-%d-review-worker", launchOut.ActionID)
		if cp["name"] != wantName {
			t.Fatalf("connector params.name = %v, want %q", cp["name"], wantName)
		}
		instr, _ := cp["instruction"].(string)
		if !strings.HasPrefix(instr, "Brief from ") || !strings.Contains(instr, "Approved Spawn Thread") || !strings.Contains(instr, "Inspect the diff carefully.") {
			t.Fatalf("connector params.instruction not wrapped in consigne: %q", instr)
		}
	})

	// --- Deliverable 2: GET /api/v3/ui/model-selection JSON contract ---
	t.Run("UIModelSelectionJSONContract", func(t *testing.T) {
		u30, u50 := 30.0, 50.0
		resetsAt := clk.now.Add(3 * time.Hour).UTC().Format(time.RFC3339)
		resp, raw := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/quotas", map[string]any{
			"quotas": []map[string]any{
				{"provider": "anthropic", "scope": "", "window_name": "5h", "utilization": u30, "resets_at": resetsAt},
				{"provider": "google", "scope": "gemini", "window_name": "5h", "utilization": u50, "resets_at": resetsAt},
			},
		}, machHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put quotas status=%d body=%s", resp.StatusCode, string(raw))
		}

		msResp, msBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/model-selection", nil, opHeaders)
		if msResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/model-selection status=%d body=%s", msResp.StatusCode, string(msBody))
		}
		var ms struct {
			ToolAccounts []map[string]any          `json:"tool_accounts"`
			Levels       map[string]map[string]any `json:"levels"`
		}
		if err := json.Unmarshal(msBody, &ms); err != nil {
			t.Fatalf("unmarshal model-selection: %v", err)
		}
		for _, k := range []string{"10", "20", "30", "40", "50"} {
			lv, ok := ms.Levels[k]
			if !ok {
				t.Fatalf("missing level key %q in %v", k, ms.Levels)
			}
			if _, ok := lv["model"].(string); !ok {
				t.Fatalf("level %s missing flat model field: %v", k, lv)
			}
			if _, ok := lv["tool_account"].(string); !ok {
				t.Fatalf("level %s missing tool_account field: %v", k, lv)
			}
		}
		if len(ms.ToolAccounts) < 2 {
			t.Fatalf("expected >= 2 tool_accounts, got %d", len(ms.ToolAccounts))
		}
		foundAnthropic := false
		for _, acc := range ms.ToolAccounts {
			if _, ok := acc["filling"]; !ok {
				t.Fatalf("tool_account missing filling field: %v", acc)
			}
			if _, ok := acc["active_sessions"]; !ok {
				t.Fatalf("tool_account missing active_sessions field: %v", acc)
			}
			if _, ok := acc["idle_sessions"]; !ok {
				t.Fatalf("tool_account missing idle_sessions field: %v", acc)
			}
			if _, ok := acc["scopes"]; !ok {
				t.Fatalf("tool_account missing scopes field: %v", acc)
			}
			if acc["provider"] == "anthropic" {
				foundAnthropic = true
				wins, ok := acc["windows"].([]any)
				if !ok || len(wins) == 0 {
					t.Fatalf("anthropic tool_account missing windows: %v", acc)
				}
				w0 := wins[0].(map[string]any)
				if w0["window"] != "5h" {
					t.Fatalf("windows[0].window = %v, want 5h", w0["window"])
				}
			}
		}
		if !foundAnthropic {
			t.Fatalf("anthropic account not found in %v", ms.ToolAccounts)
		}
	})

	// --- Deliverable 4: handleUICloseAction scope and type guards ---
	t.Run("UICloseActionScopeAndTypeGuards", func(t *testing.T) {
		var compactID, spawnID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, requested_at)
			VALUES ('agora/session.compact', $1, 'operator', 'owner', 1, 'requested', $2)
			RETURNING id
		`, declOut.SessionID, clk.now).Scan(&compactID); err != nil {
			t.Fatalf("insert compact action: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, requested_at)
			VALUES ('agora/host.session.spawn', $1, 'operator', 'owner', 1, 'requested', $2)
			RETURNING id
		`, declOut.SessionID, clk.now).Scan(&spawnID); err != nil {
			t.Fatalf("insert spawn action: %v", err)
		}

		// Non-closable spawn action -> 404.
		resp, raw := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", spawnID), map[string]any{
			"state": "done",
		}, opHeaders)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("close spawn action status=%d, want 404: %s", resp.StatusCode, string(raw))
		}

		// Closable compact action -> 200, then second close -> 409.
		resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", compactID), map[string]any{
			"state": "done",
		}, opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("close compact action status=%d, want 200: %s", resp.StatusCode, string(raw))
		}
		resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", compactID), map[string]any{
			"state": "cancelled",
		}, opHeaders)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("second close compact action status=%d, want 409: %s", resp.StatusCode, string(raw))
		}

		// Foreign user's compact action must return 404 even to a platform_admin operator.
		var otherUserID, otherMachID, otherAgentID, otherSessID, otherCompactID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, state)
			VALUES ('other', 'Other', 'other@example.test', FALSE, 'active')
			RETURNING id
		`).Scan(&otherUserID); err != nil {
			t.Fatalf("insert other user: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'other-host', 'machine') RETURNING id
		`, otherUserID).Scan(&otherMachID); err != nil {
			t.Fatalf("insert other machine: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			VALUES ($1, 'gemini', 'other-agent', 'demo') RETURNING id
		`, otherMachID).Scan(&otherAgentID); err != nil {
			t.Fatalf("insert other agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at)
			VALUES ($1, 'oth01', 'gemini', 'poll', $2) RETURNING id
		`, otherAgentID, clk.now).Scan(&otherSessID); err != nil {
			t.Fatalf("insert other session: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, requested_at)
			VALUES ('agora/session.compact', $1, 'operator', 'other', 1, 'requested', $2)
			RETURNING id
		`, otherSessID, clk.now).Scan(&otherCompactID); err != nil {
			t.Fatalf("insert other compact action: %v", err)
		}
		resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", otherCompactID), map[string]any{
			"state": "done",
		}, opHeaders)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("close foreign compact action status=%d, want 404: %s", resp.StatusCode, string(raw))
		}
	})

	// --- Deliverable 5 (PG17): WorkerRepo credit_failover SQL anti-loop + dormant filter ---
	t.Run("WorkerRepoCreditSessionAntiLoopSQL", func(t *testing.T) {
		var thID int64
		var agID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, declOut.SessionID).Scan(&agID); err != nil {
			t.Fatalf("lookup agent_id: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id)
			VALUES ('Alert Self-Warm Check', $1, 'open', 'personal', $2)
			RETURNING id
		`, agID, ownerUserID).Scan(&thID); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
			VALUES ($1, $2, $3, 'member')
		`, thID, agID, declOut.SessionID); err != nil {
			t.Fatalf("insert participant: %v", err)
		}
		// Post a credit_exhausted system alert caused by this session: must NOT count as waiting.
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, caused_by_agent, caused_by_session, content, event, event_data, created_at)
			VALUES ($1, $2, 'system', $3, $4, 'Credit exhausted', 'invited', '{"by":"credit_exhausted"}'::jsonb, $5)
		`, thID, ownerUserID, agID, declOut.SessionID, clk.now); err != nil {
			t.Fatalf("insert credit alert msg: %v", err)
		}
		// Insert an abandoned auto handoff and a pending terminate action.
		if _, err := pool.Exec(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, requested_at, abandoned_at, trigger_kind)
			VALUES ($1, $2, 'abandoned', 'operator', 'Odea', $3, $4, $4, 'auto')
		`, declOut.SessionID, agID, ownerUserID, clk.now.Add(-10*time.Minute)); err != nil {
			t.Fatalf("insert abandoned handoff: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, requested_at)
			VALUES ('agora/session.terminate', $1, 'operator', 'Odea', 1, 'requested', $2)
		`, declOut.SessionID, clk.now); err != nil {
			t.Fatalf("insert terminate action: %v", err)
		}

		rows, err := workerRepo.ListOpenCreditSessions(ctx, ownerUserID, time.Now())
		if err != nil {
			t.Fatalf("ListOpenCreditSessions: %v", err)
		}
		var found bool
		for _, r := range rows {
			if r.SessionID != declOut.SessionID {
				continue
			}
			found = true
			if r.WaitingSince != nil || len(r.WaitingThreadIDs) != 0 || r.CreditSwitchedLineage {
				t.Fatalf("expected no waiting message and no switch, got %+v", r)
			}
			if !r.HasPendingTerminate {
				t.Fatal("expected HasPendingTerminate=true")
			}
			if r.LastAbandonedAt == nil {
				t.Fatal("expected LastAbandonedAt to be populated")
			}
			if r.LastGlobalAutoAt == nil {
				t.Fatal("expected LastGlobalAutoAt to be populated")
			}
		}
		if !found {
			t.Fatalf("session %d not found in ListOpenCreditSessions", declOut.SessionID)
		}

		// A message from someone else waits; an earlier session of the lineage was switched.
		var otherAgentID, rootID, msgID, switchID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			SELECT machine_id, 'gemini', 'waiting-author', 'demo' FROM agents WHERE id = $1
			RETURNING id
		`, agID).Scan(&otherAgentID); err != nil {
			t.Fatalf("insert author: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			SELECT $1, $2, 'message', $3, 'Please go on', s.started_at + interval '1 minute'
			FROM sessions s WHERE s.id = $4
			RETURNING id
		`, thID, ownerUserID, otherAgentID, declOut.SessionID).Scan(&msgID); err != nil {
			t.Fatalf("insert waiting message: %v", err)
		}
		var midID int64
		for code, dst := range map[string]*int64{"cswr1": &rootID, "cswm1": &midID} {
			if err := pool.QueryRow(ctx, `
				INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at)
				VALUES ($1, $2, 'gemini', 'poll', $3) RETURNING id
			`, agID, code, clk.now).Scan(dst); err != nil {
				t.Fatalf("insert session %s: %v", code, err)
			}
		}
		// The first handoff is marked as a switch when its launch is queued, the second is a plain one.
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, requested_at, due_at, trigger_kind)
			VALUES ($1, $2, 'handoff_note', 'operator', 'Odea', $3, $4, $4, 'auto') RETURNING id
		`, rootID, agID, ownerUserID, clk.now).Scan(&switchID); err != nil {
			t.Fatalf("insert switch handoff: %v", err)
		}
		act, err := workerRepo.CreateWorkerAction(ctx, domain.Action{
			Type: domain.ActionTypeSessionSpawn, TargetSessionID: &rootID, RequesterKind: "operator", RequesterHandle: "Odea",
			State: domain.ActionStateRequested, RequestedAt: clk.now,
		})
		if err != nil {
			t.Fatalf("create launch action: %v", err)
		}
		orchRepo := postgres.NewOrchestrationRepo(pool)
		held := func() bool {
			st, err := orchRepo.GetDeliverySessionState(ctx, rootID)
			if err != nil {
				t.Fatalf("GetDeliverySessionState: %v", err)
			}
			return st.HeldAt != nil
		}
		// A session paused by a connector not yet updated is no longer held back.
		if _, err := pool.Exec(ctx, `UPDATE sessions SET push_paused_at = $2 WHERE id = $1`, rootID, clk.now); err != nil {
			t.Fatalf("pause session: %v", err)
		}
		if held() {
			t.Fatal("a session waiting to hand over must still receive its messages")
		}
		if ok, err := workerRepo.UpdateHandoffRescueLaunch(ctx, switchID, "note", act.ID, clk.now); err != nil || !ok {
			t.Fatalf("UpdateHandoffRescueLaunch = (%v, %v)", ok, err)
		}
		if !held() {
			t.Fatal("a session being switched must not be woken while its successor starts")
		}
		if _, err := pool.Exec(ctx, `
			UPDATE handoffs SET state = 'done', due_at = NULL, done_at = $2, successor_session_id = $3 WHERE id = $1
		`, switchID, clk.now, midID); err != nil {
			t.Fatalf("complete switch: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, requested_at, done_at, handoff_note, successor_session_id)
			VALUES ($1, $2, 'done', 'operator', 'Odea', $3, $4, $4, 'note', $5)
		`, midID, agID, ownerUserID, clk.now, declOut.SessionID); err != nil {
			t.Fatalf("insert plain handoff: %v", err)
		}
		rows, err = workerRepo.ListOpenCreditSessions(ctx, ownerUserID, time.Now())
		if err != nil {
			t.Fatalf("ListOpenCreditSessions: %v", err)
		}
		for _, r := range rows {
			switch r.SessionID {
			case declOut.SessionID:
				if r.WaitingSince == nil || len(r.WaitingThreadIDs) != 1 || r.WaitingThreadIDs[0] != thID {
					t.Errorf("waiting = %v in %v, want thread %d", r.WaitingSince, r.WaitingThreadIDs, thID)
				}
				if !r.CreditSwitchedLineage {
					t.Error("expected the switch of an earlier session to count for its lineage")
				}
			case rootID:
				if r.CreditSwitchedLineage {
					t.Error("the first session of the lineage was not a product of a switch")
				}
			}
		}
	})

	// --- Suspending a provider holds messages for its open sessions (#176) ---
	t.Run("SuspensionHoldsDelivery", func(t *testing.T) {
		var agID, authorID, thID, accountID, sessID int64
		scan := func(dst *int64, query string, args ...any) {
			t.Helper()
			if err := pool.QueryRow(ctx, query, args...).Scan(dst); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := pool.Exec(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		scan(&agID, `SELECT agent_id FROM sessions WHERE id = $1`, declOut.SessionID)
		scan(&authorID, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			SELECT machine_id, 'zcode', 'suspension-author', 'demo' FROM agents WHERE id = $1 RETURNING id
		`, agID)
		scan(&sessID, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at)
			VALUES ($1, 'susp1', 'gemini', 'push', $2) RETURNING id
		`, agID, clk.now.Add(-time.Hour))
		scan(&thID, `
			INSERT INTO threads (subject, created_by, state, scope, owner_user_id)
			VALUES ('Suspension check', $1, 'open', 'personal', $2) RETURNING id
		`, agID, ownerUserID)
		exec(`
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')
		`, thID, agID, sessID)
		scan(&accountID, `
			INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
			VALUES ($1, 'google', 'Google', 'subscription', 'google:susp')
			ON CONFLICT DO NOTHING RETURNING id
		`, ownerUserID)
		exec(`
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'Please go on', $4)
		`, thID, ownerUserID, authorID, clk.now.Add(time.Minute))

		orchRepo := postgres.NewOrchestrationRepo(pool)
		suspend := func(on bool) {
			t.Helper()
			resp, raw := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/tool-accounts/%d/suspended", accountID),
				map[string]any{"suspended": on}, opHeaders)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("suspended=%v status=%d: %s", on, resp.StatusCode, string(raw))
			}
		}
		check := func(step string, want bool) {
			t.Helper()
			one, err := orchRepo.GetDeliverySessionState(ctx, sessID)
			if err != nil {
				t.Fatalf("GetDeliverySessionState: %v", err)
			}
			many, err := orchRepo.GetDeliverySessionStates(ctx, []int64{sessID})
			if err != nil {
				t.Fatalf("GetDeliverySessionStates: %v", err)
			}
			if one.Suspended != want || many[sessID].Suspended != want {
				t.Errorf("%s: held = %v and %v, want %v", step, one.Suspended, many[sessID].Suspended, want)
			}
			items, err := orchRepo.FetchUndeliveredItems(ctx, one, 0, 0, 50)
			if err != nil {
				t.Fatalf("FetchUndeliveredItems: %v", err)
			}
			if (len(items) == 0) != want {
				t.Errorf("%s: %d items delivered, held = %v", step, len(items), want)
			}
			held, err := workerRepo.ListHeldMessages(ctx, ownerUserID, clk.now)
			if err != nil {
				t.Fatalf("ListHeldMessages: %v", err)
			}
			if h := held[sessID]; h.Since.IsZero() || len(h.ThreadIDs) != 1 || h.ThreadIDs[0] != thID {
				t.Errorf("%s: held messages = %+v, want one in thread %d", step, h, thID)
			}
		}

		check("active", false)
		// A suspension made before the rule, and suspending again on top of it.
		exec(`
			INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by) VALUES ($1, 'suspended', 'confirmed', 'owner')
		`, accountID)
		check("suspended before the rule", false)
		suspend(true)
		check("suspended again", false)
		suspend(false)
		check("resumed", false)
		suspend(true)
		check("suspended", true)
		suspend(true)
		check("suspended twice", true)
		suspend(false)
		check("resumed at last", false)
	})
}
