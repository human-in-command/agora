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
)

func TestEphemeralTaskWorkerLifecycleIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-task-worker")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-task-worker",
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

	// Setup operator + enroll machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "task-worker-secret-code",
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
	if cookieHeader == "" {
		t.Fatal("missing interface cookie")
	}
	uiHeaders := map[string]string{
		"Cookie":            cookieHeader,
		"X-Agora-Interface": "1",
	}

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "worker-host",
		"account": "operator",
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

	appResp, appBody := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, uiHeaders)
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
			{"tool": "gemini", "version": "1.0.0", "provider": "google"},
		},
	}, machHeaders)
	if instResp.StatusCode != http.StatusOK {
		t.Fatalf("installations status=%d body=%s", instResp.StatusCode, string(instBody))
	}

	// Declare a persistent parent agent session.
	parentResp, parentBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "claude-code",
		"adapter":     "claude-code",
		"name":        "coordinator",
		"repo":        "agora",
		"role":        "coordinator",
		"session_key": "parent-key-474",
		"wake_mode":   "push",
	}, machHeaders)
	if parentResp.StatusCode != http.StatusOK {
		t.Fatalf("declare parent status=%d body=%s", parentResp.StatusCode, string(parentBody))
	}
	var parentOut struct {
		SessionID int64  `json:"session_id"`
		Code      string `json:"code"`
	}
	_ = json.Unmarshal(parentBody, &parentOut)
	parentHeaders := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", parentOut.SessionID),
	}

	outputSchema := map[string]any{
		"type":                 "object",
		"required":             []string{"verdict", "files", "count"},
		"additionalProperties": false,
		"properties": map[string]any{
			"verdict": map[string]any{"type": "string", "enum": []string{"pass", "fail"}},
			"files":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"count":   map[string]any{"type": "integer"},
		},
	}

	// 1. Access control: UI endpoints reject output_schema with 403.
	for _, uiPath := range []string{"/api/v3/ui/sessions/spawn", "/api/v3/ui/sessions/launch"} {
		resp, body := rtJSON(t, srv, http.MethodPost, uiPath, map[string]any{
			"machine":       "worker-host",
			"tool":          "gemini",
			"role":          "ui-attempt",
			"output_schema": outputSchema,
			"new_thread":    map[string]any{"subject": "UI rejected"},
		}, uiHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s with output_schema = %d %s, want 403", uiPath, resp.StatusCode, string(body))
		}
	}

	// Non-session machine token on /api/v3/sessions/spawn with output_schema also returns 403.
	machSpawnResp, machSpawnBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/spawn", map[string]any{
		"machine":       "worker-host",
		"tool":          "gemini",
		"role":          "mach-attempt",
		"output_schema": outputSchema,
		"new_thread":    map[string]any{"subject": "Machine rejected"},
	}, machHeaders)
	if machSpawnResp.StatusCode != http.StatusForbidden {
		t.Fatalf("machine spawn with output_schema = %d %s, want 403", machSpawnResp.StatusCode, string(machSpawnBody))
	}

	// Persistent session calling /api/v3/sessions/me/deliver returns 409 no_task_contract.
	noContractResp, noContractBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/me/deliver", map[string]any{
		"output": map[string]any{"verdict": "pass"},
	}, parentHeaders)
	if noContractResp.StatusCode != http.StatusConflict {
		t.Fatalf("deliver without task_contract = %d %s, want 409", noContractResp.StatusCode, string(noContractBody))
	}

	// 2. Parent opens an existing thread (#A), then spawns an ephemeral worker into a
	// separate new_thread (#B) with origin_thread_id=#A so deliver without thread_id
	// proves parameters.thread_id (#B) takes precedence over origin_thread_id (#A).
	parentThreadResp, parentThreadBody := rtJSON(t, srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Parent origin thread #A",
		"participants": []string{"coordinator@worker-host#" + parentOut.Code},
	}, uiHeaders)
	if parentThreadResp.StatusCode != http.StatusCreated {
		t.Fatalf("create parent thread = %d %s", parentThreadResp.StatusCode, string(parentThreadBody))
	}
	var parentThreadOut struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(parentThreadBody, &parentThreadOut)
	if parentThreadOut.ID <= 0 {
		t.Fatalf("missing parent thread id: %s", string(parentThreadBody))
	}

	spawnResp, spawnBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/spawn", map[string]any{
		"machine":          "worker-host",
		"tool":             "gemini",
		"because":          "bounded audit task",
		"role":             "ephemeral-auditor",
		"brief":            "Audit files and return structured JSON.",
		"origin_thread_id": parentThreadOut.ID,
		"output_schema":    outputSchema,
		"new_thread": map[string]any{
			"subject": "Ephemeral worker test #B",
		},
	}, parentHeaders)
	if spawnResp.StatusCode != http.StatusCreated {
		t.Fatalf("spawn ephemeral worker = %d %s", spawnResp.StatusCode, string(spawnBody))
	}
	var spawnOut struct {
		ActionID int64 `json:"action_id"`
		ThreadID int64 `json:"thread_id"`
	}
	_ = json.Unmarshal(spawnBody, &spawnOut)
	if spawnOut.ActionID <= 0 || spawnOut.ThreadID <= 0 {
		t.Fatalf("missing action_id/thread_id in spawn response: %s", string(spawnBody))
	}
	if spawnOut.ThreadID == parentThreadOut.ID {
		t.Fatalf("expected new_thread id to differ from parent origin thread %d", parentThreadOut.ID)
	}

	// Declare worker session linked to spawn action_id.
	workerResp, workerBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"name":        "worker-gemini",
		"repo":        "agora",
		"role":        "ephemeral-auditor",
		"session_key": "ephemeral-key-1",
		"wake_mode":   "push",
		"action_id":   spawnOut.ActionID,
	}, machHeaders)
	if workerResp.StatusCode != http.StatusOK {
		t.Fatalf("declare worker = %d %s", workerResp.StatusCode, string(workerBody))
	}
	var workerOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(workerBody, &workerOut)
	workerHeaders := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", workerOut.SessionID),
	}

	// 3. Verify welcome sheet replaces persistent listening with output_schema + agora deliver.
	welResp, welBody := rtJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/welcome?access=command", workerOut.SessionID), nil, workerHeaders)
	if welResp.StatusCode != http.StatusOK {
		t.Fatalf("welcome = %d %s", welResp.StatusCode, string(welBody))
	}
	welText := string(welBody)
	if strings.Contains(welText, "then stay listening") {
		t.Fatalf("welcome sheet still instructs persistent listening:\n%s", welText)
	}
	for _, want := range []string{"agora deliver", "Expected output schema:", "verdict", "immediately terminates this session"} {
		if !strings.Contains(welText, want) {
			t.Fatalf("welcome sheet missing %q:\n%s", want, welText)
		}
	}

	// 4. Invalid delivery payload returns 409 Conflict (why + what_to_do) WITHOUT terminating session.
	badResp, badBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/me/deliver", map[string]any{
		"output": map[string]any{
			"verdict": "maybe",
			"files":   []any{"ok.go", 123},
		},
	}, workerHeaders)
	if badResp.StatusCode != http.StatusConflict {
		t.Fatalf("invalid deliver = %d %s, want 409", badResp.StatusCode, string(badBody))
	}
	var errOut struct {
		Error    string `json:"error"`
		Why      string `json:"why"`
		WhatToDo string `json:"what_to_do"`
	}
	_ = json.Unmarshal(badBody, &errOut)
	if errOut.Error != "delivery_contract_violation" || errOut.Why == "" || errOut.WhatToDo == "" {
		t.Fatalf("unexpected 409 envelope: %s", string(badBody))
	}
	// Verify session is still open and has no terminate action queued.
	ctx := context.Background()
	var termCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM actions
		WHERE target_session_id = $1 AND type IN ('terminate', 'agora/host.session.terminate')
	`, workerOut.SessionID).Scan(&termCount); err != nil {
		t.Fatalf("count terminate actions after 409: %v", err)
	}
	if termCount != 0 {
		t.Fatalf("expected 0 terminate actions after 409, got %d", termCount)
	}

	// 5. Valid delivery returns 200 OK, posts machine-readable event_data in target thread, and triggers TerminateSession.
	okResp, okBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/me/deliver", map[string]any{
		"output": map[string]any{
			"verdict": "pass",
			"files":   []string{"server/internal/domain/task_contract.go"},
			"count":   1,
		},
		"summary": "Audit passed on 1 file",
	}, workerHeaders)
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("valid deliver = %d %s", okResp.StatusCode, string(okBody))
	}
	var deliverOut struct {
		Status              string `json:"status"`
		ThreadID            int64  `json:"thread_id"`
		MessageID           int64  `json:"message_id"`
		TerminationActionID int64  `json:"termination_action_id"`
	}
	_ = json.Unmarshal(okBody, &deliverOut)
	if deliverOut.Status != "delivered" || deliverOut.ThreadID != spawnOut.ThreadID || deliverOut.MessageID <= 0 {
		t.Fatalf("unexpected deliver response: %s", string(okBody))
	}
	if deliverOut.TerminationActionID <= 0 {
		t.Fatalf("expected immediate termination_action_id > 0, got %s", string(okBody))
	}

	// Check message in target thread carries machine-readable event_data.
	msgsResp, msgsBody := rtJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", spawnOut.ThreadID), nil, parentHeaders)
	if msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("list messages = %d %s", msgsResp.StatusCode, string(msgsBody))
	}
	var msgsOut struct {
		Items []struct {
			ID        int64          `json:"id"`
			EventData map[string]any `json:"event_data"`
		} `json:"items"`
	}
	_ = json.Unmarshal(msgsBody, &msgsOut)
	foundDelivery := false
	for _, m := range msgsOut.Items {
		if m.ID == deliverOut.MessageID {
			if m.EventData["kind"] == "task_delivery" && m.EventData["status"] == "delivered" {
				if outObj, ok := m.EventData["output"].(map[string]any); ok && outObj["verdict"] == "pass" {
					foundDelivery = true
				}
			}
		}
	}
	if !foundDelivery {
		t.Fatalf("expected structured task_delivery event_data in thread messages: %s", string(msgsBody))
	}

	// UI thread-session endpoint must also reject output_schema with 403.
	uiThreadResp, uiThreadBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/sessions", spawnOut.ThreadID), map[string]any{
		"machine":       "worker-host",
		"tool":          "gemini",
		"role":          "ui-thread-attempt",
		"output_schema": outputSchema,
	}, uiHeaders)
	if uiThreadResp.StatusCode != http.StatusForbidden {
		t.Fatalf("/api/v3/ui/threads/{id}/sessions with output_schema = %d %s, want 403", uiThreadResp.StatusCode, string(uiThreadBody))
	}

	// 6. Explicit blockage path: spawns a second ephemeral worker, delivers {"blocked": "..."} -> 200 + TerminateSession.
	spawn2Resp, spawn2Body := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/spawn", map[string]any{
		"machine":       "worker-host",
		"tool":          "gemini",
		"because":       "blocked test",
		"role":          "ephemeral-blocked",
		"brief":         "Attempt task.",
		"output_schema": outputSchema,
		"thread_id":     spawnOut.ThreadID,
	}, parentHeaders)
	if spawn2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("spawn worker 2 = %d %s", spawn2Resp.StatusCode, string(spawn2Body))
	}
	var spawn2Out struct {
		ActionID int64 `json:"action_id"`
	}
	_ = json.Unmarshal(spawn2Body, &spawn2Out)

	w2Resp, w2Body := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"name":        "worker-gemini",
		"repo":        "agora",
		"role":        "ephemeral-blocked",
		"session_key": "ephemeral-key-2",
		"wake_mode":   "push",
		"action_id":   spawn2Out.ActionID,
	}, machHeaders)
	if w2Resp.StatusCode != http.StatusOK {
		t.Fatalf("declare worker 2 = %d %s", w2Resp.StatusCode, string(w2Body))
	}
	var w2Out struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(w2Body, &w2Out)
	w2Headers := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", w2Out.SessionID),
	}

	blkResp, blkBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/me/deliver", map[string]any{
		"blocked": "Missing access to target repository.",
	}, w2Headers)
	if blkResp.StatusCode != http.StatusOK {
		t.Fatalf("blocked deliver = %d %s", blkResp.StatusCode, string(blkBody))
	}
	var blkOut struct {
		Status              string `json:"status"`
		MessageID           int64  `json:"message_id"`
		TerminationActionID int64  `json:"termination_action_id"`
	}
	_ = json.Unmarshal(blkBody, &blkOut)
	if blkOut.Status != "blocked" || blkOut.MessageID <= 0 || blkOut.TerminationActionID <= 0 {
		t.Fatalf("unexpected blocked deliver response: %s", string(blkBody))
	}
}
