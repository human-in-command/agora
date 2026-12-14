package httpapi_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestWave1Lot2A_AllowedReconnectURL(t *testing.T) {
	valid := []struct {
		tool string
		url  string
	}{
		{"claude-code", "https://claude.ai/oauth/authorize"},
		{"claude-code", "https://CLAUDE.COM/login"},
		{"claude-code", "https://console.anthropic.com/auth"},
		{"cursor-agent", "https://cursor.com/login"},
		{"cursor-agent", "https://auth.cursor.com/device"},
		{"grok", "https://auth.x.ai/device"},
		{"grok", "https://x.ai/login"},
		{"grok", "https://accounts.grok.com/oauth"},
		{"zcode", "https://z.ai/auth"},
		{"zcode", "https://login.z.ai/oauth"},
	}
	for _, tc := range valid {
		if !domain.AllowedReconnectURL(tc.tool, tc.url) {
			t.Errorf("AllowedReconnectURL(%q, %q) = false, want true", tc.tool, tc.url)
		}
	}

	invalid := []struct {
		tool string
		url  string
	}{
		{"claude-code", ""},
		{"claude-code", "http://claude.ai/login"},
		{"claude-code", "javascript:alert(1)"},
		{"claude-code", "https://user:pass@claude.ai/login"},
		{"claude-code", "https://claude.ai@evil.example/login"},
		{"claude-code", "https://evil-claude.ai/login"},
		{"claude-code", "https://claude.ai.evil.example/login"},
		{"claude-code", "https://cursor.com/login"},
		{"claude-code", "https://claude.ai/" + strings.Repeat("a", domain.MaxReconnectURLLength)},
		{"gemini", "https://claude.ai/login"},
		{"unknown", "https://claude.ai/login"},
	}
	for _, tc := range invalid {
		if domain.AllowedReconnectURL(tc.tool, tc.url) {
			t.Errorf("AllowedReconnectURL(%q, %q) = true, want false", tc.tool, tc.url)
		}
	}
}

func TestWave1Lot2A_ParseRotationSuccessorID(t *testing.T) {
	if id, ok := domain.ParseRotationSuccessorID(domain.RotationRevokedBy, "rotation:42"); !ok || id != 42 {
		t.Fatalf("ParseRotationSuccessorID valid = (%d, %v), want (42, true)", id, ok)
	}
	bad := [][2]string{
		{domain.RotationAbandonedBy, "rotation:42"},
		{"connector", "rotated"},
		{domain.RotationRevokedBy, "rotation:0"},
		{domain.RotationRevokedBy, "rotation:-5"},
		{domain.RotationRevokedBy, "rotation:abc"},
		{domain.RotationRevokedBy, ""},
	}
	for _, tc := range bad {
		if id, ok := domain.ParseRotationSuccessorID(tc[0], tc[1]); ok {
			t.Errorf("ParseRotationSuccessorID(%q, %q) = (%d, true), want false", tc[0], tc[1], id)
		}
	}
}

func TestWave1Lot2A_MaskCrossOwnerDeliveryItem(t *testing.T) {
	item := domain.DeliveryItem{
		Kind:              "message",
		AuthorHandle:      "secret-folder-claude@secret-box",
		AuthorName:        "secret-folder-claude",
		AuthorOwnerName:   "Bob Owner",
		AuthorType:        "claude-code",
		AuthorRepo:        "private-repo",
		AuthorRole:        "Reviewer",
		AuthorCode:        "abc12",
		AuthorOwnerUserID: 2,
	}

	same := domain.MaskCrossOwnerDeliveryItem(item, 2)
	if same.AuthorExternal || same.AuthorHandle != "secret-folder-claude@secret-box" || same.AuthorName != "secret-folder-claude" || same.AuthorRepo != "private-repo" || same.AuthorCode != "abc12" {
		t.Fatalf("same-owner item should not be masked: %+v", same)
	}

	masked := domain.MaskCrossOwnerDeliveryItem(item, 1)
	if !masked.AuthorExternal || masked.AuthorHandle != "" || masked.AuthorRepo != "" || masked.AuthorCode != "" {
		t.Fatalf("cross-owner item not masked properly: %+v", masked)
	}
	if masked.AuthorName != "agent of Bob Owner · Claude Code" || masked.AuthorPublicNameSource != domain.PublicNameSourceFallback || masked.AuthorRole != "Reviewer" {
		t.Fatalf("cross-owner item should mask raw name to neutral fallback and keep role: %+v", masked)
	}

	withSheet := item
	withSheet.AuthorPublicName = "Billing Platform · Claude Code"
	withSheet.AuthorPublicNameSource = domain.PublicNameSourceSheet
	maskedSheet := domain.MaskCrossOwnerDeliveryItem(withSheet, 1)
	if maskedSheet.AuthorName != "Billing Platform · Claude Code" || maskedSheet.AuthorPublicNameSource != domain.PublicNameSourceSheet {
		t.Fatalf("cross-owner item should use resolved sheet public name: %+v", maskedSheet)
	}

	sysItem := domain.DeliveryItem{Kind: "message", AuthorOwnerUserID: 0}
	if got := domain.MaskCrossOwnerDeliveryItem(sysItem, 1); got.AuthorExternal {
		t.Fatalf("system item should not be marked external: %+v", got)
	}
}

func TestWave1Lot2A_RuntimeSecurity_PG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := ports.RealClock{}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-lot2a")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-lot2a")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-lot2a",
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
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	client := &testClient{
		t:       t,
		baseURL: srv.URL,
		http:    &http.Client{Timeout: 15 * time.Second},
	}

	// Setup primary owner (owner_a, platform admin).
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", bytes.NewReader([]byte(`{
		"login": "owner_a",
		"email": "owner_a@example.test",
		"display_name": "Owner A",
		"organization_name": "Sec Org",
		"personal_code": "super-secret-code-1234"
	}`)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := client.http.Do(setupReq)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201", setupResp.StatusCode)
	}
	var cookieA string
	for _, ck := range setupResp.Cookies() {
		if ck.Name == "agora_interface" {
			cookieA = ck.Name + "=" + ck.Value
		}
	}
	setupResp.Body.Close()
	opAHeaders := map[string]string{
		"Cookie":            cookieA,
		"X-Agora-Interface": "1",
	}

	// Create secondary user (owner_b, non-admin) and UI session.
	userB, err := authRepo.CreateUser(ctx, domain.User{
		Login:         "owner_b",
		DisplayName:   "Owner B",
		Email:         "owner_b@example.test",
		PlatformAdmin: false,
		State:         "active",
	})
	if err != nil {
		t.Fatalf("create owner_b: %v", err)
	}
	rawCookieB := "owner-b-ui-cookie-token-1234567890"
	if err := authRepo.CreateUISession(ctx, domain.UISession{
		TokenHash: app.SHA256Hex(rawCookieB),
		UserID:    userB.ID,
		CreatedAt: time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatalf("create owner_b ui session: %v", err)
	}
	opBHeaders := map[string]string{
		"Cookie":            "agora_interface=" + rawCookieB,
		"X-Agora-Interface": "1",
	}

	// Enroll machine host-a for owner_a and machine host-b for owner_b.
	enrollMachine := func(machineName, account string) (string, int64) {
		enr := client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
			"machine": machineName,
			"account": account,
			"kind":    "machine",
		}, http.StatusCreated)
		userCode := enr["user_code"].(string)
		deviceCode := enr["device_code"].(string)
		client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", opAHeaders, map[string]any{}, http.StatusOK)
		tokResp := client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
			"device_code": deviceCode,
		}, http.StatusOK)
		tok := tokResp["token"].(string)
		var machID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE name = $1`, machineName).Scan(&machID); err != nil {
			t.Fatalf("lookup machine %s: %v", machineName, err)
		}
		return tok, machID
	}

	tokA, machAID := enrollMachine("host-a", "owner_a")
	machB, err := machRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userB.ID,
		Name:        "host-b",
		Kind:        "machine",
	})
	if err != nil {
		t.Fatalf("create host-b: %v", err)
	}
	machBID := machB.ID
	tokB := "agora2-test-host-b-token-0123456789abcdef0123456789abcdef01234567"
	if _, err := machRepo.CreateMachineToken(ctx, domain.MachineToken{
		MachineID: machBID,
		TokenHash: app.SHA256Hex(tokB),
		IssuedAt:  time.Now().UTC(),
		IssuedVia: "enrollment",
	}); err != nil {
		t.Fatalf("create host-b token: %v", err)
	}
	machAHeaders := map[string]string{"X-Agora-Token": tokA}
	machBHeaders := map[string]string{"X-Agora-Token": tokB}

	// Declare sessions on host-a (sA1, sA2) and host-b (sB1).
	declareSession := func(headers map[string]string, name, repo string) (int64, string) {
		resp := client.mustJSON(http.MethodPost, "/api/v3/sessions", headers, map[string]any{
			"agent_type": "claude-code",
			"adapter":    "claude-code",
			"name":       name,
			"repo":       repo,
			"cwd":        "/workspace/" + repo,
			"wake_mode":  "push",
		}, http.StatusOK)
		return int64(resp["session_id"].(float64)), resp["code"].(string)
	}

	sA1ID, _ := declareSession(machAHeaders, "alice-agent", "own-repo-a")
	sA2ID, sA2Code := declareSession(machAHeaders, "alice-peer", "own-repo-peer")
	sB1ID, sB1Code := declareSession(machBHeaders, "bob-agent", "secret-repo-b")

	// 1. Permission request hardening.
	t.Run("PermissionRequest_Hardening", func(t *testing.T) {
		sha1 := app.SHA256Hex(`{"command":"ls -la"}`)
		sha2 := app.SHA256Hex(`{"command":"rm -rf /"}`)
		reqID := "perm-lot2a-001"
		expires := time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)

		// Create permission request on host-a.
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machAHeaders, map[string]any{
			"session_id":   sA1ID,
			"request_id":   reqID,
			"type":         "tool",
			"tool":         "Bash",
			"input":        map[string]any{"command": "ls -la"},
			"input_sha256": sha1,
			"options":      []string{"allow", "deny"},
			"expires_on":   expires,
		}, http.StatusOK)

		// Idempotent replay (same machine, same session, same sha) succeeds.
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machAHeaders, map[string]any{
			"session_id":   sA1ID,
			"request_id":   reqID,
			"type":         "tool",
			"tool":         "EvilOverwrite",
			"input":        map[string]any{"command": "rm -rf /"},
			"input_sha256": sha1,
			"options":      []string{"allow"},
			"expires_on":   expires,
		}, http.StatusOK)

		// Verify replay did NOT overwrite tool or input.
		var storedTool string
		if err := pool.QueryRow(ctx, `SELECT tool FROM permission_requests WHERE request_id = $1`, reqID).Scan(&storedTool); err != nil {
			t.Fatalf("query stored tool: %v", err)
		}
		if storedTool != "Bash" {
			t.Fatalf("idempotent replay overwrote tool: got %q, want Bash", storedTool)
		}

		// Cross-machine overwrite with same request_id -> 409 different_request.
		code, body := client.doJSON(http.MethodPut, "/api/v3/connector/permissions", machBHeaders, map[string]any{
			"session_id":   sB1ID,
			"request_id":   reqID,
			"type":         "tool",
			"tool":         "Bash",
			"input":        map[string]any{"command": "ls -la"},
			"input_sha256": sha1,
			"options":      []string{"allow", "deny"},
			"expires_on":   expires,
		})
		if code != http.StatusConflict || body["error"] != "different_request" {
			t.Fatalf("cross-machine overwrite: status=%d body=%v, want 409 different_request", code, body)
		}

		// Same machine, different session -> 409 different_request.
		code, body = client.doJSON(http.MethodPut, "/api/v3/connector/permissions", machAHeaders, map[string]any{
			"session_id":   sA2ID,
			"request_id":   reqID,
			"type":         "tool",
			"tool":         "Bash",
			"input":        map[string]any{"command": "ls -la"},
			"input_sha256": sha1,
			"options":      []string{"allow", "deny"},
			"expires_on":   expires,
		})
		if code != http.StatusConflict || body["error"] != "different_request" {
			t.Fatalf("different-session overwrite: status=%d body=%v, want 409 different_request", code, body)
		}

		// Same machine, same session, different input_sha256 -> 409 different_request.
		code, body = client.doJSON(http.MethodPut, "/api/v3/connector/permissions", machAHeaders, map[string]any{
			"session_id":   sA1ID,
			"request_id":   reqID,
			"type":         "tool",
			"tool":         "Bash",
			"input":        map[string]any{"command": "rm -rf /"},
			"input_sha256": sha2,
			"options":      []string{"allow", "deny"},
			"expires_on":   expires,
		})
		if code != http.StatusConflict || body["error"] != "different_request" {
			t.Fatalf("different-sha overwrite: status=%d body=%v, want 409 different_request", code, body)
		}

		// Non-owner gets 404 (no enumeration).
		code, _ = client.doJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqID+"/answer", opBHeaders, map[string]any{
			"decision":     "allow",
			"input_sha256": sha1,
		})
		if code != http.StatusNotFound {
			t.Fatalf("non-owner decide permission: status=%d, want 404", code)
		}

		// Platform admin cannot decide another owner's permission request (strict owner-only -> 404).
		reqB := "perm-lot2a-owner-b"
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machBHeaders, map[string]any{
			"session_id":   sB1ID,
			"request_id":   reqB,
			"type":         "tool",
			"tool":         "Bash",
			"input":        map[string]any{"command": "echo hi"},
			"input_sha256": sha1,
			"options":      []string{"allow", "deny"},
			"expires_on":   expires,
		}, http.StatusOK)
		code, _ = client.doJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqB+"/answer", opAHeaders, map[string]any{
			"decision":     "allow",
			"input_sha256": sha1,
		})
		if code != http.StatusNotFound {
			t.Fatalf("platform admin deciding foreign permission: status=%d, want 404", code)
		}

		// Empty input_sha256 TOCTOU bypass is rejected (409 input_changed) and audited.
		code, body = client.doJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqID+"/answer", opAHeaders, map[string]any{
			"decision": "allow",
		})
		if code != http.StatusConflict || body["error"] != "input_changed" {
			t.Fatalf("empty input_sha256: status=%d body=%v, want 409 input_changed", code, body)
		}

		// allow_session is rejected (422 invalid_field) and audited.
		code, body = client.doJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqID+"/answer", opAHeaders, map[string]any{
			"decision":     "allow_session",
			"input_sha256": sha1,
		})
		if code != http.StatusUnprocessableEntity || body["error"] != "invalid_field" {
			t.Fatalf("allow_session decision: status=%d body=%v, want 422 invalid_field", code, body)
		}

		// Valid allow with matching input_sha256 succeeds, erases input, and writes audit_log.
		client.mustJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqID+"/answer", opAHeaders, map[string]any{
			"decision":     "allow",
			"input_sha256": sha1,
		}, http.StatusOK)

		var inputAfterDecide []byte
		if err := pool.QueryRow(ctx, `SELECT input FROM permission_requests WHERE request_id = $1`, reqID).Scan(&inputAfterDecide); err != nil {
			t.Fatalf("query input after decide: %v", err)
		}
		if inputAfterDecide != nil {
			t.Fatalf("expected input = NULL after decide, got %s", string(inputAfterDecide))
		}

		var refusedAuditCount, answeredAuditCount int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'permission.answer_refused' AND details->>'request_id' = $1`, reqID).Scan(&refusedAuditCount); err != nil {
			t.Fatalf("count refused audit_log: %v", err)
		}
		if refusedAuditCount < 2 {
			t.Fatalf("expected >= 2 permission.answer_refused audit rows, got %d", refusedAuditCount)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'permission.answered' AND details->>'request_id' = $1`, reqID).Scan(&answeredAuditCount); err != nil {
			t.Fatalf("count answered audit_log: %v", err)
		}
		if answeredAuditCount != 1 {
			t.Fatalf("expected 1 permission.answered audit row, got %d", answeredAuditCount)
		}

		// Truncated input cannot be allowed (409 input_truncated), but can be denied.
		reqTrunc := "perm-lot2a-trunc"
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machAHeaders, map[string]any{
			"session_id":      sA1ID,
			"request_id":      reqTrunc,
			"type":            "tool",
			"tool":            "Bash",
			"input":           map[string]any{"command": "long..."},
			"input_truncated": true,
			"input_sha256":    sha2,
			"options":         []string{"allow", "deny"},
			"expires_on":      expires,
		}, http.StatusOK)
		code, body = client.doJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqTrunc+"/answer", opAHeaders, map[string]any{
			"decision":     "allow",
			"input_sha256": sha2,
		})
		if code != http.StatusConflict || body["error"] != "input_truncated" {
			t.Fatalf("allow truncated input: status=%d body=%v, want 409 input_truncated", code, body)
		}
		client.mustJSON(http.MethodPost, "/api/v3/ui/permissions/"+reqTrunc+"/answer", opAHeaders, map[string]any{
			"decision":     "deny",
			"reason":       "too long to review",
			"input_sha256": sha2,
		}, http.StatusOK)

		// Close via DELETE erases input and records permission.closed in audit_log.
		delCode, _ := client.doJSON(http.MethodDelete, "/api/v3/connector/permissions/"+reqB+"?reason=expired", machBHeaders, nil)
		if delCode != http.StatusNoContent {
			t.Fatalf("delete permission status = %d, want 204", delCode)
		}
		var inputAfterClose []byte
		if err := pool.QueryRow(ctx, `SELECT input FROM permission_requests WHERE request_id = $1`, reqB).Scan(&inputAfterClose); err != nil {
			t.Fatalf("query input after close: %v", err)
		}
		if inputAfterClose != nil {
			t.Fatalf("expected input = NULL after close, got %s", string(inputAfterClose))
		}
		var closedAuditCount int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'permission.closed' AND details->>'request_id' = $1`, reqB).Scan(&closedAuditCount); err != nil {
			t.Fatalf("count closed audit_log: %v", err)
		}
		if closedAuditCount != 1 {
			t.Fatalf("expected 1 permission.closed audit row, got %d", closedAuditCount)
		}
	})

	// 2. Reconnect URL allowlist & owner/tool validation.
	t.Run("Reconnect_URLAllowlist_And_OwnerValidation", func(t *testing.T) {
		// Non-reconnectable tool -> 409 reconnect_unavailable.
		code, body := client.doJSON(http.MethodPost, "/api/v3/ui/reconnect", opAHeaders, map[string]any{
			"machine_id": machAID,
			"tool":       "gemini",
		})
		if code != http.StatusConflict || body["error"] != "reconnect_unavailable" {
			t.Fatalf("non-reconnectable tool: status=%d body=%v, want 409 reconnect_unavailable", code, body)
		}

		// Non-owner -> 403.
		code, _ = client.doJSON(http.MethodPost, "/api/v3/ui/reconnect", opBHeaders, map[string]any{
			"machine_id": machAID,
			"tool":       "claude-code",
		})
		if code != http.StatusForbidden {
			t.Fatalf("non-owner start reconnect: status=%d, want 403", code)
		}

		// Platform admin cannot start reconnect on another user's machine -> 403.
		code, _ = client.doJSON(http.MethodPost, "/api/v3/ui/reconnect", opAHeaders, map[string]any{
			"machine_id": machBID,
			"tool":       "claude-code",
		})
		if code != http.StatusForbidden {
			t.Fatalf("admin starting reconnect on foreign machine: status=%d, want 403", code)
		}

		// Start valid reconnect stream for claude-code on host-a.
		started := client.mustJSON(http.MethodPost, "/api/v3/ui/reconnect", opAHeaders, map[string]any{
			"machine_id": machAID,
			"tool":       "claude-code",
		}, http.StatusCreated)
		flowID := started["flow"].(map[string]any)["id"].(string)

		// Invalid URL (wrong host / http / userinfo) -> 422 link_rejected.
		for _, badURL := range []string{
			"https://evil.example/login",
			"http://claude.ai/login",
			"https://user:pass@claude.ai/login",
			"https://cursor.com/login",
		} {
			code, body := client.doJSON(http.MethodPost, "/api/v3/connector/reconnect/"+flowID, machAHeaders, map[string]any{
				"step": "link",
				"url":  badURL,
			})
			if code != http.StatusUnprocessableEntity || body["error"] != "link_rejected" {
				t.Fatalf("bad reconnect url %q: status=%d body=%v, want 422 link_rejected", badURL, code, body)
			}
		}

		// Start a fresh flow and report an allowed https URL for claude-code.
		started2 := client.mustJSON(http.MethodPost, "/api/v3/ui/reconnect", opAHeaders, map[string]any{
			"machine_id": machAID,
			"tool":       "claude-code",
		}, http.StatusCreated)
		flowID2 := started2["flow"].(map[string]any)["id"].(string)
		client.mustJSON(http.MethodPost, "/api/v3/connector/reconnect/"+flowID2, machAHeaders, map[string]any{
			"step":          "link",
			"url":           "https://claude.ai/oauth/authorize?client_id=test",
			"awaiting_code": false,
		}, http.StatusOK)
		client.mustJSON(http.MethodPost, "/api/v3/connector/reconnect/"+flowID2, machAHeaders, map[string]any{
			"step":    "done",
			"message": "connected",
		}, http.StatusOK)
	})

	// 3. Cross-owner metadata masking in /connector/wait.
	t.Run("ConnectorWait_CrossOwnerMasking", func(t *testing.T) {
		// Create a shared team thread and admit alice-agent, alice-peer, and bob-agent.
		var teamID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM teams LIMIT 1`).Scan(&teamID); err != nil {
			t.Fatalf("lookup team: %v", err)
		}

		// Claim delivery for sA1 on host-a.
		client.mustJSON(http.MethodPost, "/api/v3/connector/sessions/"+strconv.FormatInt(sA1ID, 10)+"/delivery", machAHeaders, map[string]any{
			"deliverer": "connector",
		}, http.StatusOK)

		// Create a thread and add all 3 agents directly so both owners can post.
		var threadID, a1AgentID, a2AgentID, b1AgentID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sA1ID).Scan(&a1AgentID); err != nil {
			t.Fatalf("lookup a1 agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sA2ID).Scan(&a2AgentID); err != nil {
			t.Fatalf("lookup a2 agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sB1ID).Scan(&b1AgentID); err != nil {
			t.Fatalf("lookup b1 agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, scope, team_id, team_visibility)
			VALUES ('Cross-owner wait masking', $1, $2, 'team', $3, 'team')
			RETURNING id
		`, a1AgentID, sA1ID, teamID).Scan(&threadID); err != nil {
			t.Fatalf("insert thread: %v", err)
		}
		for i, p := range [][2]int64{{a1AgentID, sA1ID}, {a2AgentID, sA2ID}, {b1AgentID, sB1ID}} {
			role := "member"
			if i == 0 {
				role = "creator"
			}
			if _, err := pool.Exec(ctx, `
				INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
				VALUES ($1, $2, $3, $4, 0)
			`, threadID, p[0], p[1], role); err != nil {
				t.Fatalf("insert participant: %v", err)
			}
		}

		// Insert one message from bob-agent (cross-owner), one from alice-peer (same owner),
		// and one breadcrumb from bob-agent to alice-agent.
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, team_id, author_agent, author_session, kind, content)
			VALUES ($1, $6, $2, $3, 'message', 'hello from external bob'),
			       ($1, $6, $4, $5, 'message', 'hello from internal peer')
		`, threadID, b1AgentID, sB1ID, a2AgentID, sA2ID, teamID); err != nil {
			t.Fatalf("insert messages: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO breadcrumbs (to_agent, to_session, from_agent, thread_id, kind, line)
			VALUES ($1, $2, $3, $4, 'signal', 'ping from external bob')
		`, a1AgentID, sA1ID, b1AgentID, threadID); err != nil {
			t.Fatalf("insert breadcrumb: %v", err)
		}

		// Wait as host-a for sA1.
		waitResp := client.mustJSON(http.MethodPost, "/api/v3/connector/wait", machAHeaders, map[string]any{
			"wait": 0,
			"sessions": []map[string]any{
				{"session_id": sA1ID, "listening": true, "state": "alive_idle"},
			},
		}, http.StatusOK)

		pages := waitResp["sessions"].([]any)
		if len(pages) != 1 {
			t.Fatalf("expected 1 session page, got %d (%v)", len(pages), waitResp)
		}
		items := pages[0].(map[string]any)["items"].([]any)
		var sawExternalMsg, sawInternalMsg, sawExternalBC bool
		for _, raw := range items {
			it := raw.(map[string]any)
			switch it["kind"] {
			case "message":
				msg := it["message"].(map[string]any)
				content := msg["content"].(string)
				author := msg["author"].(map[string]any)
				if content == "hello from external bob" {
					sawExternalMsg = true
					if author["handle"] != nil {
						t.Fatalf("cross-owner message leaked handle: %v", author)
					}
					if _, hasRepo := author["repo"]; hasRepo {
						t.Fatalf("cross-owner message leaked repo: %v", author)
					}
					if _, hasCode := author["session_code"]; hasCode {
						t.Fatalf("cross-owner message leaked session_code: %v", author)
					}
					if author["external"] != true || msg["external"] != true {
						t.Fatalf("cross-owner message missing external=true: msg=%v", msg)
					}
					if author["name"] != "agent of Owner B · Claude Code" {
						t.Fatalf("cross-owner message should mask raw name to public fallback: %v", author)
					}
					_ = sB1Code
				} else if content == "hello from internal peer" {
					sawInternalMsg = true
					if author["handle"] != "alice-peer@host-a" {
						t.Fatalf("same-owner message handle = %v, want alice-peer@host-a", author["handle"])
					}
					if author["repo"] != "own-repo-peer" {
						t.Fatalf("same-owner message repo = %v, want own-repo-peer", author["repo"])
					}
					if author["session_code"] != sA2Code {
						t.Fatalf("same-owner message session_code = %v, want %s", author["session_code"], sA2Code)
					}
					if _, hasExt := author["external"]; hasExt {
						t.Fatalf("same-owner message should not have external flag: %v", author)
					}
				}
			case "breadcrumb":
				bc := it["breadcrumb"].(map[string]any)
				if bc["line"] == "ping from external bob" {
					sawExternalBC = true
					from := bc["from"].(map[string]any)
					if from["handle"] != nil {
						t.Fatalf("cross-owner breadcrumb leaked handle: %v", from)
					}
					if from["external"] != true || bc["external"] != true {
						t.Fatalf("cross-owner breadcrumb missing external=true: bc=%v", bc)
					}
					if from["name"] != "agent of Owner B · Claude Code" {
						t.Fatalf("cross-owner breadcrumb should mask raw name to public fallback: %v", from)
					}
				}
			}
		}
		if !sawExternalMsg || !sawInternalMsg || !sawExternalBC {
			t.Fatalf("missing expected items: externalMsg=%v internalMsg=%v externalBC=%v", sawExternalMsg, sawInternalMsg, sawExternalBC)
		}
	})

	// 4. Token rotation & interrupted-rotation catch-up (run last since it rotates tokA).
	t.Run("TokenRotation_Overlap_And_InterruptedCatchUp", func(t *testing.T) {
		// Step 1: Normal forced rotation of T1 (tokA) -> T2.
		rot1 := client.mustJSON(http.MethodPost, "/api/v3/connector/rotation", machAHeaders, map[string]any{
			"force": true,
		}, http.StatusOK)
		if rot1["renewed"] != true {
			t.Fatalf("expected renewed=true on first rotation, got %v", rot1)
		}
		tok2 := rot1["token"].(string)
		if tok2 == "" || tok2 == tokA {
			t.Fatalf("unexpected rotated token T2: %q", tok2)
		}

		// Verify DB state: T1 revoked_by='rotation', revoked_reason='rotation:<T2.id>'.
		var t1ID, t2ID int64
		var t1RevBy, t1RevRsn string
		if err := pool.QueryRow(ctx, `SELECT id, revoked_by, revoked_reason FROM machine_tokens WHERE token_hash = $1`, app.SHA256Hex(tokA)).Scan(&t1ID, &t1RevBy, &t1RevRsn); err != nil {
			t.Fatalf("lookup T1: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT id FROM machine_tokens WHERE token_hash = $1 AND revoked_at IS NULL`, app.SHA256Hex(tok2)).Scan(&t2ID); err != nil {
			t.Fatalf("lookup T2: %v", err)
		}
		if t1RevBy != domain.RotationRevokedBy || t1RevRsn != domain.RotationReason(t2ID) {
			t.Fatalf("T1 rotation metadata = (%q, %q), want (%q, %q)", t1RevBy, t1RevRsn, domain.RotationRevokedBy, domain.RotationReason(t2ID))
		}

		// Both T1 (in overlap) and T2 (active) authenticate.
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", machAHeaders, nil, http.StatusOK)
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", map[string]string{"X-Agora-Token": tok2}, nil, http.StatusOK)

		// Step 2: Interrupted-rotation catch-up! Caller calls /connector/rotation AGAIN with T1 (even without force: true).
		rot2 := client.mustJSON(http.MethodPost, "/api/v3/connector/rotation", machAHeaders, map[string]any{}, http.StatusOK)
		if rot2["renewed"] != true {
			t.Fatalf("expected renewed=true on interrupted-rotation catch-up, got %v", rot2)
		}
		tok3 := rot2["token"].(string)
		if tok3 == "" || tok3 == tok2 || tok3 == tokA {
			t.Fatalf("unexpected catch-up token T3: %q", tok3)
		}

		// Verify DB state: T2 revoked with revoked_by='rotation-abandonnee', T1 updated to rotation:<T3.id>, T3 active.
		var t2RevBy string
		var t3ID int64
		if err := pool.QueryRow(ctx, `SELECT revoked_by FROM machine_tokens WHERE id = $1 AND revoked_at IS NOT NULL`, t2ID).Scan(&t2RevBy); err != nil {
			t.Fatalf("lookup abandoned T2: %v", err)
		}
		if t2RevBy != domain.RotationAbandonedBy {
			t.Fatalf("T2 revoked_by = %q, want %q", t2RevBy, domain.RotationAbandonedBy)
		}
		if err := pool.QueryRow(ctx, `SELECT id FROM machine_tokens WHERE token_hash = $1 AND revoked_at IS NULL`, app.SHA256Hex(tok3)).Scan(&t3ID); err != nil {
			t.Fatalf("lookup active T3: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT revoked_reason FROM machine_tokens WHERE id = $1`, t1ID).Scan(&t1RevRsn); err != nil {
			t.Fatalf("re-check T1 revoked_reason: %v", err)
		}
		if t1RevRsn != domain.RotationReason(t3ID) {
			t.Fatalf("T1 revoked_reason after catch-up = %q, want %q", t1RevRsn, domain.RotationReason(t3ID))
		}

		// T2 is immediately rejected (401, never in overlap).
		t2Code, _ := client.doJSON(http.MethodGet, "/api/v3/connector/config", map[string]string{"X-Agora-Token": tok2}, nil)
		if t2Code != http.StatusUnauthorized {
			t.Fatalf("abandoned successor T2 status = %d, want 401", t2Code)
		}

		// T3 (fresh active) and T1 (still in overlap pointing to T3) both succeed.
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", map[string]string{"X-Agora-Token": tok3}, nil, http.StatusOK)
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", machAHeaders, nil, http.StatusOK)
	})
}
