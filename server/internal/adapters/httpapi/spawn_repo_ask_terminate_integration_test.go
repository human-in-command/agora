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

	"odea/server/internal/adapters/httpapi"
	"odea/server/internal/adapters/postgres"
	"odea/server/internal/app"
)

func TestNestedRepoSpawnHumanRecipientAndTerminateJobIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-lot-m")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-lot-m",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		EventBus:      bus,
		Ephemeral:     eph,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	ctx := context.Background()

	// Setup operator user and enroll workstation machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "alice",
		"email":             "alice@example.test",
		"display_name":      "Alice",
		"organization_name": "Test Org",
		"personal_code":     "alice-secret-code-1234",
	}, map[string]string{"X-Odea-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "odea_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	if cookieHeader == "" {
		t.Fatal("missing interface cookie")
	}
	opHeaders := map[string]string{
		"Cookie":           cookieHeader,
		"X-Odea-Interface": "1",
	}

	var ownerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'alice'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("lookup alice user id: %v", err)
	}

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation",
		"account": "alice",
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
	machHeaders := map[string]string{"X-Odea-Token": tokOut.Token}

	var machineID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'workstation'`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("lookup workstation machine id: %v", err)
	}

	// Declare installation with nested repository and confirm repository inventory choices.
	resp, raw := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool": "claude-code",
				"capabilities": map[string]any{
					"repositories": []map[string]any{
						{"name": "forge-local", "path": "/home/dev/projects/infra/forge-local", "source": "session"},
					},
				},
			},
		},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put installations status %d: %s", resp.StatusCode, raw)
	}

	resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
		"roots": map[string]string{
			"/home/dev": "confirmed",
		},
		"repositories": map[string]string{
			"/home/dev/projects/infra/forge-local":   "confirmed",
			"/home/dev/projects/infra/unlisted-repo": "confirmed",
		},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put choices status %d: %s", resp.StatusCode, raw)
	}

	// 1. Verify GET /api/v3/connector/folders includes confirmed repositories.
	resp, raw = rtJSON(t, srv, http.MethodGet, "/api/v3/connector/folders", nil, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connector folders status %d: %s", resp.StatusCode, raw)
	}
	var foldersResp struct {
		Folders []string `json:"folders"`
	}
	_ = json.Unmarshal(raw, &foldersResp)
	foundConfirmed := false
	for _, f := range foldersResp.Folders {
		if f == "/home/dev/projects/infra/unlisted-repo" {
			foundConfirmed = true
			break
		}
	}
	if !foundConfirmed {
		t.Fatalf("expected confirmed repository in connector folders, got %v", foldersResp.Folders)
	}

	// 2. Verify spawn with nested project suffix "infra/forge-local" resolves to declared "forge-local".
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":    "workstation",
		"tool":       "claude-code",
		"repository": "infra/forge-local",
		"role":       "Smoke Worker",
		"brief":      "Check nested repo spawn",
		"new_thread": map[string]any{"subject": "Nested repo smoke"},
	}, opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch nested repo status %d: %s", resp.StatusCode, raw)
	}
	var launchResp struct {
		Action struct {
			ID         int64          `json:"id"`
			Parameters map[string]any `json:"parameters"`
		} `json:"action"`
		ThreadID int64 `json:"thread_id"`
	}
	_ = json.Unmarshal(raw, &launchResp)
	if got := launchResp.Action.Parameters["repository"]; got != "forge-local" {
		t.Fatalf("expected resolved repository=forge-local, got %v", got)
	}
	if got := launchResp.Action.Parameters["folder"]; got != "" {
		t.Fatalf("expected empty folder when declared repo matched, got %v", got)
	}

	// Also verify spawn with confirmed but undeclared nested repo falls back to folder path.
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":    "workstation",
		"tool":       "claude-code",
		"repository": "infra/unlisted-repo",
		"role":       "Unlisted Worker",
		"brief":      "Check confirmed choice fallback",
		"thread_id":  launchResp.ThreadID,
	}, opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch unlisted repo status %d: %s", resp.StatusCode, raw)
	}
	var unlistedResp struct {
		Action struct {
			Parameters map[string]any `json:"parameters"`
		} `json:"action"`
	}
	_ = json.Unmarshal(raw, &unlistedResp)
	if got := unlistedResp.Action.Parameters["folder"]; got != "/home/dev/projects/infra/unlisted-repo" {
		t.Fatalf("expected folder=/home/dev/projects/infra/unlisted-repo, got %v", got)
	}

	// 3. Complete the first spawn action with job + session_key, declare the session, and verify terminate.
	spawnKey := "702d24eb-bdad-48e3-8882-39d4c0e2dfec"
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", launchResp.Action.ID), map[string]any{
		"state": "done",
		"result": map[string]any{
			"job":         "702d24eb",
			"session_key": spawnKey,
		},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("spawn action result status %d: %s", resp.StatusCode, raw)
	}

	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "smoke-claude",
		"agent_type":  "claude-code",
		"adapter":     "claude-code",
		"repo":        "forge-local",
		"role":        "Smoke Worker",
		"session_key": spawnKey,
		"action_id":   launchResp.Action.ID,
		"cwd":         "/home/dev/projects/infra/forge-local",
		"wake_mode":   "push",
	}, machHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("declare session status %d: %s", resp.StatusCode, raw)
	}
	var sessResp struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(raw, &sessResp)
	if sessResp.SessionID <= 0 {
		t.Fatalf("expected positive session_id, got %s", raw)
	}

	// 4. Verify human --to alice@agora works even with duplicate human agent rows in PostgreSQL.
	// Simulate legacy human agent row on workstation (lower ID) plus newer human agent row on agora machine.
	var legacyHumanID, agoraMachineID, newerHumanID int64
	err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, last_seen_at)
		VALUES ($1, 'human', 'alice', '', $2, $3)
		ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id
	`, machineID, ownerUserID, clk.Now().Add(-time.Hour)).Scan(&legacyHumanID)
	if err != nil {
		t.Fatalf("insert legacy human agent: %v", err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, 'agora', 'application', TRUE, TRUE)
		ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
		RETURNING id
	`, ownerUserID).Scan(&agoraMachineID)
	if err != nil {
		t.Fatalf("insert agora machine: %v", err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, last_seen_at)
		VALUES ($1, 'human', 'alice', 'agora', $2, $3)
		ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id
	`, agoraMachineID, ownerUserID, clk.Now()).Scan(&newerHumanID)
	if err != nil {
		t.Fatalf("insert newer human agent: %v", err)
	}

	// Put ONLY the legacy human agent in thread_participants (matching live production state).
	_, err = pool.Exec(ctx, `
		DELETE FROM thread_participants WHERE thread_id = $1 AND agent_id = $2
	`, launchResp.ThreadID, newerHumanID)
	if err != nil {
		t.Fatalf("clean newer human participant: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
		VALUES ($1, $2, NULL, 'member', 0)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, launchResp.ThreadID, legacyHumanID)
	if err != nil {
		t.Fatalf("insert legacy human participant: %v", err)
	}

	// Agent catches up on the thread (blind-write guard), then asks alice@agora -> must succeed (201).
	sessHeaders := map[string]string{
		"X-Odea-Token":   tokOut.Token,
		"X-Odea-Session": fmt.Sprintf("%d", sessResp.SessionID),
	}
	rtJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", launchResp.ThreadID), nil, sessHeaders)
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", launchResp.ThreadID), map[string]any{
		"content":    "Please confirm the deployment window.",
		"recipients": []string{"alice@agora"},
	}, sessHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("ask alice@odea status %d: %s", resp.StatusCode, raw)
	}

	// Also verify a non-participant non-human agent is still rejected with 422 recipient_not_participant.
	_, err = pool.Exec(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'gemini', 'outsider-agent', '')
		ON CONFLICT (machine_id, name) DO NOTHING
	`, machineID)
	if err != nil {
		t.Fatalf("insert outsider agent: %v", err)
	}
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", launchResp.ThreadID), map[string]any{
		"content":    "Should fail for non-participant.",
		"recipients": []string{"outsider-agent@workstation"},
	}, sessHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for non-participant agent, got %d: %s", resp.StatusCode, raw)
	}

	// 5. Terminate the spawned session -> verify job is included in terminate parameters.
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/terminate", sessResp.SessionID), map[string]any{
		"reason": "smoke test complete",
	}, opHeaders)
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusCreated {
		t.Fatalf("terminate session status %d: %s", resp.StatusCode, raw)
	}
	var termResp struct {
		Action struct {
			ID         int64          `json:"id"`
			Parameters map[string]any `json:"parameters"`
		} `json:"action"`
	}
	_ = json.Unmarshal(raw, &termResp)
	if got := termResp.Action.Parameters["job"]; got != "702d24eb" {
		t.Fatalf("expected terminate action parameter job=702d24eb, got %v (full params: %v)", got, termResp.Action.Parameters)
	}

	// Complete the terminate action with state="done" -> verify session ended_at & end_reason="stop_requested".
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", termResp.Action.ID), map[string]any{
		"state":  "done",
		"detail": "stopped job 702d24eb",
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("terminate action result status %d: %s", resp.StatusCode, raw)
	}

	var endedAt *time.Time
	var endReason *string
	err = pool.QueryRow(ctx, `SELECT ended_at, end_reason FROM sessions WHERE id = $1`, sessResp.SessionID).Scan(&endedAt, &endReason)
	if err != nil {
		t.Fatalf("query terminated session: %v", err)
	}
	if endedAt == nil {
		t.Fatal("expected sessions.ended_at to be set after terminate action completed with done")
	}
	if endReason == nil || *endReason != "stop_requested" {
		t.Fatalf("expected sessions.end_reason=stop_requested, got %v", endReason)
	}
}
