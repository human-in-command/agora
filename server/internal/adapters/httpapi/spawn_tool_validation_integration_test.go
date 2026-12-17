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

func TestSpawnToolValidationAndAsyncFailureEchoIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-spawn-validation")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-spawn-validation",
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

	// Setup operator user and enroll machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "operator-secret-code-1234",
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
	if cookieHeader == "" {
		t.Fatal("missing interface cookie")
	}
	opHeaders := map[string]string{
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

	// Declare installations on worker-host, and exclude codex via choices.
	resp, raw := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{"tool": "claude-code", "version": "2.1.0"},
			{"tool": "gemini", "version": "0.9.0"},
			{"tool": "cursor-agent", "version": "1.2.0"},
			{"tool": "codex", "version": "0.5.0"},
		},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put installations status %d: %s", resp.StatusCode, raw)
	}
	resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
		"tools": map[string]string{
			"claude-code":  "confirmed",
			"gemini":       "confirmed",
			"cursor-agent": "confirmed",
			"codex":        "excluded",
		},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put choices status %d: %s", resp.StatusCode, raw)
	}

	// (a) Verify tool alias normalization: "claude" -> "claude-code", "cursor" -> "cursor-agent", "gemini-cli" -> "gemini".
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":    "worker-host",
		"tool":       "claude",
		"role":       "alias-worker",
		"brief":      "Check alias normalization",
		"new_thread": map[string]any{"subject": "Spawn validation thread"},
	}, opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch with alias 'claude' status %d: %s", resp.StatusCode, raw)
	}
	var launchClaude struct {
		Action struct {
			ID         int64          `json:"id"`
			Parameters map[string]any `json:"parameters"`
		} `json:"action"`
		ThreadID int64 `json:"thread_id"`
	}
	_ = json.Unmarshal(raw, &launchClaude)
	if got := launchClaude.Action.Parameters["tool"]; got != "claude-code" {
		t.Fatalf("expected normalized tool=claude-code, got %v", got)
	}

	for _, tc := range []struct {
		alias string
		want  string
	}{
		{alias: "cursor", want: "cursor-agent"},
		{alias: "gemini-cli", want: "gemini"},
	} {
		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine":   "worker-host",
			"tool":      tc.alias,
			"thread_id": launchClaude.ThreadID,
		}, opHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("launch with alias %q status %d: %s", tc.alias, resp.StatusCode, raw)
		}
		var out struct {
			Action struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"action"`
		}
		_ = json.Unmarshal(raw, &out)
		if got := out.Action.Parameters["tool"]; got != tc.want {
			t.Fatalf("alias %q resolved to %v, want %q", tc.alias, got, tc.want)
		}
	}

	// (b) Unknown tool must return 422 invalid_field listing available tools;
	// an excluded tool is the owner's decision refusing the launch: 409 with
	// the tool, the machine and the gesture.
	var threadsBefore int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM threads`).Scan(&threadsBefore); err != nil {
		t.Fatalf("count threads before invalid launch: %v", err)
	}

	for _, badTool := range []string{"nonexistent-tool"} {
		resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
			"machine":    "worker-host",
			"tool":       badTool,
			"new_thread": map[string]any{"subject": "Should not be created"},
		}, opHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("launch with %q status = %d, want 422: %s", badTool, resp.StatusCode, raw)
		}
		var errResp struct {
			Error  string `json:"error"`
			Why    string `json:"why"`
			Fields []struct {
				Name string `json:"name"`
			} `json:"fields"`
		}
		_ = json.Unmarshal(raw, &errResp)
		if errResp.Error != "invalid_field" {
			t.Fatalf("launch with %q error = %q, want invalid_field", badTool, errResp.Error)
		}
		if len(errResp.Fields) == 0 || errResp.Fields[0].Name != "tool" {
			t.Fatalf("launch with %q fields = %+v, want field 'tool'", badTool, errResp.Fields)
		}
		for _, wantAvail := range []string{"claude-code", "cursor-agent", "gemini"} {
			if !strings.Contains(errResp.Why, wantAvail) {
				t.Fatalf("launch with %q why=%q missing available tool %q", badTool, errResp.Why, wantAvail)
			}
		}
		if strings.Contains(errResp.Why, "available:") && strings.Contains(errResp.Why[strings.Index(errResp.Why, "available:"):], "codex") {
			t.Fatalf("launch with %q why=%q must not list excluded tool codex as available", badTool, errResp.Why)
		}
	}

	// The excluded tool says which tool, which machine, and what unblocks it.
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":    "worker-host",
		"tool":       "codex",
		"new_thread": map[string]any{"subject": "Should not be created"},
	}, opHeaders)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("launch with excluded codex status = %d, want 409: %s", resp.StatusCode, raw)
	}
	var excludedResp struct {
		Error    string `json:"error"`
		Why      string `json:"why"`
		WhatToDo string `json:"what_to_do"`
	}
	_ = json.Unmarshal(raw, &excludedResp)
	if excludedResp.Error != "tool_excluded" {
		t.Fatalf("launch with excluded codex error = %q, want tool_excluded", excludedResp.Error)
	}
	if !strings.Contains(excludedResp.Why, "codex") || !strings.Contains(excludedResp.Why, "worker-host") {
		t.Fatalf("launch with excluded codex why=%q, want the tool and the machine", excludedResp.Why)
	}
	if !strings.Contains(excludedResp.WhatToDo, "Machines") || !strings.Contains(excludedResp.WhatToDo, "Use") {
		t.Fatalf("launch with excluded codex what_to_do=%q, want the Machines page and the Use gesture", excludedResp.WhatToDo)
	}

	var threadsAfter int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM threads`).Scan(&threadsAfter); err != nil {
		t.Fatalf("count threads after invalid launch: %v", err)
	}
	if threadsAfter != threadsBefore {
		t.Fatalf("rejected launches created orphan threads: before=%d after=%d", threadsBefore, threadsAfter)
	}

	// (c) Async failure echo in origin thread + EventBus wakeup + idempotency.
	sub, err := bus.Subscribe(ctx, fmt.Sprintf("thread_%d", launchClaude.ThreadID))
	if err != nil {
		t.Fatalf("subscribe thread channel: %v", err)
	}
	defer func() { _ = sub.Close() }()

	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", launchClaude.Action.ID), map[string]any{
		"state":  "failed",
		"detail": "tool X is not served",
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report failed spawn result status %d: %s", resp.StatusCode, raw)
	}

	// Verify wakeup event was published on thread channel.
	select {
	case ev := <-sub.Events():
		if !strings.Contains(string(ev.Payload), "launch_failed") {
			t.Fatalf("expected launch_failed in thread wakeup payload, got %s", string(ev.Payload))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for thread wakeup event on spawn failure")
	}

	// Verify visible system message was posted in the origin thread.
	var (
		msgCount   int
		msgKind    string
		msgEvent   string
		msgContent string
	)
	if err := pool.QueryRow(ctx, `
		SELECT count(*),
		       COALESCE(MAX(kind), ''),
		       COALESCE(MAX(event), ''),
		       COALESCE(MAX(content), '')
		FROM messages
		WHERE thread_id = $1 AND event = 'launch_failed'
	`, launchClaude.ThreadID).Scan(&msgCount, &msgKind, &msgEvent, &msgContent); err != nil {
		t.Fatalf("query launch_failed message: %v", err)
	}
	if msgCount != 1 {
		t.Fatalf("expected 1 launch_failed system message, got %d", msgCount)
	}
	if msgKind != "system" || msgEvent != "launch_failed" {
		t.Fatalf("unexpected message kind=%q event=%q", msgKind, msgEvent)
	}
	for _, wantSub := range []string{"claude-code", "worker-host", "alias-worker", "tool X is not served"} {
		if !strings.Contains(msgContent, wantSub) {
			t.Fatalf("launch_failed message %q missing %q", msgContent, wantSub)
		}
	}

	// Idempotency: reporting a second result for the same action must return 409 and NOT duplicate the system message.
	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", launchClaude.Action.ID), map[string]any{
		"state":  "failed",
		"detail": "duplicate failure report",
	}, machHeaders)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate action result status = %d, want 409: %s", resp.StatusCode, raw)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE thread_id = $1 AND event = 'launch_failed'`, launchClaude.ThreadID).Scan(&msgCount); err != nil {
		t.Fatalf("recount launch_failed messages: %v", err)
	}
	if msgCount != 1 {
		t.Fatalf("expected still 1 launch_failed message after duplicate report, got %d", msgCount)
	}

	// Verify status="unsupported" maps to "rejected" and also posts a launch_failed system message.
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":   "worker-host",
		"tool":      "gemini",
		"role":      "unsupported-worker",
		"thread_id": launchClaude.ThreadID,
	}, opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch for unsupported test status %d: %s", resp.StatusCode, raw)
	}
	var launchUnsup struct {
		Action struct {
			ID int64 `json:"id"`
		} `json:"action"`
	}
	_ = json.Unmarshal(raw, &launchUnsup)

	resp, raw = rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", launchUnsup.Action.ID), map[string]any{
		"status": "unsupported",
		"detail": "adapter disabled on host",
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report unsupported spawn result status %d: %s", resp.StatusCode, raw)
	}
	var unsupRes struct {
		Action struct {
			State string `json:"state"`
		} `json:"action"`
	}
	_ = json.Unmarshal(raw, &unsupRes)
	if unsupRes.Action.State != "rejected" {
		t.Fatalf("expected unsupported to map to rejected, got %q", unsupRes.Action.State)
	}
	if err := pool.QueryRow(ctx, `
		SELECT content FROM messages
		WHERE thread_id = $1 AND event = 'launch_failed'
		ORDER BY id DESC LIMIT 1
	`, launchClaude.ThreadID).Scan(&msgContent); err != nil {
		t.Fatalf("query rejected launch_failed message: %v", err)
	}
	for _, wantSub := range []string{"rejected", "gemini", "worker-host", "unsupported-worker", "adapter disabled on host"} {
		if !strings.Contains(msgContent, wantSub) {
			t.Fatalf("rejected launch_failed message %q missing %q", msgContent, wantSub)
		}
	}
}
