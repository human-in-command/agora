package httpapi_test

import (
	"bytes"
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
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestGatewayEnhancementsIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	projectsRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	objStore := s3.NewMemoryObjectStore()
	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret keys: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Logger:        logger,
		Clock:         clk,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
	})

	doJSON := func(method, target string, payload any, headers map[string]string) (int, map[string]any, string) {
		t.Helper()
		var bodyReader io.Reader
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			bodyReader = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, target, bodyReader)
		req.RemoteAddr = "127.0.0.1:1234"
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		raw := rec.Body.String()
		var parsed map[string]any
		_ = json.Unmarshal([]byte(raw), &parsed)
		return rec.Code, parsed, raw
	}

	// Verify migration 000013 added permissions column with default 'read_write' on both tables.
	for _, tbl := range []string{"gateways", "gateway_proposals"} {
		var colDefault string
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name = $1 AND column_name = 'permissions'
		`, tbl).Scan(&colDefault); err != nil {
			t.Fatalf("migration 000013 check on %s.permissions: %v", tbl, err)
		}
		if !strings.Contains(colDefault, "read_write") {
			t.Fatalf("%s.permissions default = %q, want read_write", tbl, colDefault)
		}
	}

	// Seed operator user, UI session, operator human agent, and a participating agent session.
	var opUserID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('alice', 'Alice', 'alice@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&opUserID); err != nil {
		t.Fatalf("insert operator user: %v", err)
	}
	opUIToken := "ui-token-gw-enhancements"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(opUIToken), opUserID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert ui session: %v", err)
	}
	opHeaders := map[string]string{
		"Cookie":            "odea_interface=" + opUIToken,
		"X-Agora-Interface": "1",
	}

	var opMachineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox', 'machine', FALSE, FALSE, $2)
		RETURNING id
	`, opUserID, now).Scan(&opMachineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	machineToken := "agt-devbox-token"
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, opMachineID, app.SHA256Hex(machineToken), now); err != nil {
		t.Fatalf("insert machine token: %v", err)
	}
	var agentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'codex', 'builder', 'agora', NULL, $2, $2)
		RETURNING id
	`, opMachineID, now).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	var sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'b1001', 'Builder', 'sk-b1001', 'codex', 'push', $2, $2)
		RETURNING id
	`, agentID, now).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	agentHeaders := map[string]string{
		"X-Agora-Token":   machineToken,
		"X-Agora-Session": fmt.Sprintf("%d", sessionID),
		"X-Agora-Agent":   "builder@devbox",
	}

	// Open a thread as the operator and invite the agent session.
	code, openBody, raw := doJSON(http.MethodPost, "/api/v3/ui/threads", map[string]any{
		"subject": "Gateway Enhancements Thread",
		"content": "Initial human message from Alice.",
	}, opHeaders)
	if code != http.StatusCreated {
		t.Fatalf("open thread status=%d raw=%s", code, raw)
	}
	var threadID int64
	if thObj, ok := openBody["thread"].(map[string]any); ok {
		threadID = int64(thObj["id"].(float64))
	} else {
		threadID = int64(openBody["id"].(float64))
	}

	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants", threadID), map[string]any{
		"reason":      "why this test brings the participant in",
		"participant": "builder@devbox#b1001",
		"history":     true,
	}, opHeaders)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("invite agent status=%d raw=%s", code, raw)
	}

	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/messages", threadID), map[string]any{
		"content": "Initial human message from Alice.",
	}, opHeaders)
	if code != http.StatusCreated {
		t.Fatalf("human post message status=%d raw=%s", code, raw)
	}

	// Agent catches up before posting (blind-write guard), then posts a message.
	doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), nil, agentHeaders)
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Agent message from Builder.",
	}, agentHeaders)
	if code != http.StatusCreated {
		t.Fatalf("agent post message status=%d raw=%s", code, raw)
	}

	// Helper to create and activate a gateway with a given permission mode and duration.
	createAndActivate := func(name, perms string, durationH int) (int64, string, map[string]any) {
		t.Helper()
		payload := map[string]any{
			"name":       name,
			"duration_h": durationH,
			"history":    true,
		}
		if perms != "" {
			payload["permissions"] = perms
		}
		st, created, r := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways", threadID), payload, opHeaders)
		if st != http.StatusCreated {
			t.Fatalf("create gateway %q (%s) status=%d raw=%s", name, perms, st, r)
		}
		gwID := int64(created["id"].(float64))
		actCode := created["code"].(string)
		st, activated, r := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": actCode}, nil)
		if st != http.StatusOK {
			t.Fatalf("activate gateway %q status=%d raw=%s", name, st, r)
		}
		return gwID, activated["token"].(string), created
	}

	// 1 & 4. Create read_write gateway with extended duration (8760h = 365 days).
	rwID, rwToken, rwCreated := createAndActivate("Visum", "read_write", 8760)
	if rwCreated["permissions"] != "read_write" {
		t.Fatalf("expected permissions=read_write, got %v", rwCreated["permissions"])
	}
	expiresOn, err := time.Parse(time.RFC3339Nano, rwCreated["expires_on"].(string))
	if err != nil {
		t.Fatalf("parse expires_on: %v", err)
	}
	if diff := expiresOn.Sub(now); diff < 8759*time.Hour || diff > 8761*time.Hour {
		t.Fatalf("extended duration = %v, want ~8760h", diff)
	}

	// Extend gateway by 2160h (90 days) and verify it succeeds beyond 168h.
	code, extBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways/%d/extend", threadID, rwID), map[string]any{
		"duration_h": 2160,
	}, opHeaders)
	if code != http.StatusOK {
		t.Fatalf("extend gateway 2160h status=%d raw=%s", code, raw)
	}
	extExp, err := time.Parse(time.RFC3339Nano, extBody["expires_on"].(string))
	if err != nil {
		t.Fatalf("parse extended expires_on: %v", err)
	}
	if diff := extExp.Sub(now); diff < 2159*time.Hour || diff > 2161*time.Hour {
		t.Fatalf("extended duration after extend = %v, want ~2160h", diff)
	}

	rwHeaders := map[string]string{"X-Agora-Passerelle": rwToken}

	// Guest posts a message and deposits a document.
	code, msgPostBody, raw := doJSON(http.MethodPost, "/api/v3/gateway/messages", map[string]any{
		"content": "Hello from Visum guest!",
	}, rwHeaders)
	if code != http.StatusCreated {
		t.Fatalf("guest post message status=%d raw=%s", code, raw)
	}
	guestMsgID := int64(msgPostBody["id"].(float64))

	code, docBody, raw := doJSON(http.MethodPost, "/api/v3/gateway/documents", map[string]any{
		"title":   "Guest Spec",
		"content": "# Spec\n\nDetails.",
	}, rwHeaders)
	if code != http.StatusCreated {
		t.Fatalf("guest deposit doc status=%d raw=%s", code, raw)
	}
	docID := int64(docBody["id"].(float64))

	// Requirement 1: Verify real display name ("Visum") in /api/v3/threads/{id}/messages and /api/v3/ui/threads/{id}/messages.
	for _, path := range []string{
		fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		fmt.Sprintf("/api/v3/ui/threads/%d/messages", threadID),
	} {
		hdrs := agentHeaders
		if strings.Contains(path, "/ui/") {
			hdrs = opHeaders
		}
		st, listBody, r := doJSON(http.MethodGet, path, nil, hdrs)
		if st != http.StatusOK {
			t.Fatalf("GET %s status=%d raw=%s", path, st, r)
		}
		var msgs []any
		if v, ok := listBody["messages"].([]any); ok {
			msgs = v
		} else if v, ok := listBody["items"].([]any); ok {
			msgs = v
		} else {
			t.Fatalf("GET %s unexpected list payload: %s", path, r)
		}
		var foundGuest bool
		for _, item := range msgs {
			m := item.(map[string]any)
			if int64(m["id"].(float64)) == guestMsgID {
				foundGuest = true
				author := m["author"].(map[string]any)
				if author["name"] != "Visum" || author["display_name"] != "Visum" {
					t.Fatalf("GET %s guest message author name/display_name = %v / %v, want Visum", path, author["name"], author["display_name"])
				}
				handle, _ := author["handle"].(string)
				if !strings.HasPrefix(handle, "guest-") || !strings.HasSuffix(handle, "@gateway") {
					t.Fatalf("GET %s guest message technical handle = %q, want guest-*@gateway", path, handle)
				}
			}
		}
		if !foundGuest {
			t.Fatalf("GET %s did not contain guest message %d", path, guestMsgID)
		}
	}

	// Requirement 2: Verify author_handle in GET /api/v3/gateway/thread and GET /api/v3/gateway/wait.
	for _, gwPath := range []string{
		"/api/v3/gateway/thread",
		"/api/v3/gateway/wait?after=0&wait_s=0",
	} {
		st, viewBody, r := doJSON(http.MethodGet, gwPath, nil, rwHeaders)
		if st != http.StatusOK {
			t.Fatalf("GET %s status=%d raw=%s", gwPath, st, r)
		}
		msgs := viewBody["messages"].([]any)
		var sawHuman, sawAgent, sawGuest bool
		for _, item := range msgs {
			m := item.(map[string]any)
			kind, _ := m["kind"].(string)
			author, _ := m["author"].(string)
			handle, _ := m["author_handle"].(string)
			switch kind {
			case "human":
				sawHuman = true
				if handle != "alice@agora" {
					t.Fatalf("GET %s human author_handle = %q, want alice@agora", gwPath, handle)
				}
				if author == "" {
					t.Fatalf("GET %s human author display name is empty", gwPath)
				}
			case "agent":
				sawAgent = true
				if handle != "Builder" || strings.Contains(handle, "@") || strings.Contains(handle, "#") {
					t.Fatalf("GET %s agent author_handle = %q, want sealed display name without @machine#code", gwPath, handle)
				}
				if author != "Builder" {
					t.Fatalf("GET %s agent author = %q, want Builder", gwPath, author)
				}
			case "guest":
				sawGuest = true
				if handle != "Visum" || strings.Contains(handle, "@") {
					t.Fatalf("GET %s guest author_handle = %q, want Visum without internal handle", gwPath, handle)
				}
				if author != "Visum" {
					t.Fatalf("GET %s guest author = %q, want Visum", gwPath, author)
				}
			}
		}
		if !sawHuman || !sawAgent || !sawGuest {
			t.Fatalf("GET %s missing message kinds: human=%v agent=%v guest=%v", gwPath, sawHuman, sawAgent, sawGuest)
		}
	}

	// Requirement 3: POST /api/v3/gateway/ask creates a For You 1-click card attributed to Visum.
	code, askBody, raw := doJSON(http.MethodPost, "/api/v3/gateway/ask", map[string]any{
		"content":     "Should we ship the release now?",
		"summary":     "Release decision",
		"options":     []string{"Ship now", "Wait until tomorrow"},
		"recommended": 0,
	}, rwHeaders)
	if code != http.StatusCreated {
		t.Fatalf("POST /api/v3/gateway/ask status=%d raw=%s", code, raw)
	}
	if askBody["ok"] != true || int64(askBody["thread_id"].(float64)) != threadID {
		t.Fatalf("unexpected ask response: %v", askBody)
	}
	askMsgID := int64(askBody["message_id"].(float64))
	if askMsgID <= 0 {
		t.Fatalf("expected positive message_id, got %v", askBody["message_id"])
	}

	code, fyBody, raw := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, opHeaders)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/for-you status=%d raw=%s", code, raw)
	}
	questions := fyBody["questions"].([]any)
	var foundAskCard bool
	for _, item := range questions {
		q := item.(map[string]any)
		if int64(q["message_id"].(float64)) == askMsgID {
			foundAskCard = true
			if q["author_handle"] != "Visum" {
				t.Fatalf("For You ask card author_handle = %v, want Visum", q["author_handle"])
			}
			if q["recommended"] != float64(0) {
				t.Fatalf("For You ask card recommended = %v, want 0", q["recommended"])
			}
			opts := q["options"].([]any)
			if len(opts) != 2 || opts[0] != "Ship now" || opts[1] != "Wait until tomorrow" {
				t.Fatalf("For You ask card options = %v", opts)
			}
		}
	}
	if !foundAskCard {
		t.Fatalf("For You did not include gateway ask card %d; questions=%v", askMsgID, questions)
	}

	// Requirement 5: Full permission matrix enforcement (read_write, read_only, write_only, read_ask).
	roID, roToken, roCreated := createAndActivate("Reader", "read_only", 24)
	woID, woToken, woCreated := createAndActivate("Writer", "write_only", 24)
	raID, raToken, raCreated := createAndActivate("Asker", "read_ask", 24)

	type matrixCase struct {
		mode      string
		id        int64
		name      string
		token     string
		expiresOn string
		getThread int
		getWait   int
		getDoc    int
		postMsg   int
		postAsk   int
		postDoc   int
	}
	matrix := []matrixCase{
		{"read_write", rwID, "Visum", rwToken, extBody["expires_on"].(string), http.StatusOK, http.StatusOK, http.StatusOK, http.StatusCreated, http.StatusCreated, http.StatusCreated},
		{"read_only", roID, "Reader", roToken, roCreated["expires_on"].(string), http.StatusOK, http.StatusOK, http.StatusOK, http.StatusForbidden, http.StatusForbidden, http.StatusForbidden},
		{"write_only", woID, "Writer", woToken, woCreated["expires_on"].(string), http.StatusForbidden, http.StatusForbidden, http.StatusForbidden, http.StatusCreated, http.StatusCreated, http.StatusCreated},
		{"read_ask", raID, "Asker", raToken, raCreated["expires_on"].(string), http.StatusOK, http.StatusOK, http.StatusOK, http.StatusForbidden, http.StatusCreated, http.StatusForbidden},
	}

	assertStatus := func(mode, op string, got, want int, body map[string]any, raw string) {
		t.Helper()
		if got != want {
			t.Fatalf("mode=%s %s status=%d, want %d (raw=%s)", mode, op, got, want, raw)
		}
		if want == http.StatusForbidden && body["error"] != "gateway_permission_denied" {
			t.Fatalf("mode=%s %s error=%v, want gateway_permission_denied (raw=%s)", mode, op, body["error"], raw)
		}
	}

	for _, tc := range matrix {
		hdrs := map[string]string{"X-Agora-Passerelle": tc.token}

		// GET /api/v3/gateway/me must succeed in every permission mode and leak zero messages.
		st, meBody, meRaw := doJSON(http.MethodGet, "/api/v3/gateway/me", nil, hdrs)
		assertStatus(tc.mode, "GET /me", st, http.StatusOK, meBody, meRaw)
		if int64(meBody["id"].(float64)) != tc.id {
			t.Fatalf("mode=%s GET /me id=%v, want %d", tc.mode, meBody["id"], tc.id)
		}
		if meBody["name"] != tc.name {
			t.Fatalf("mode=%s GET /me name=%v, want %q", tc.mode, meBody["name"], tc.name)
		}
		if int64(meBody["thread_id"].(float64)) != threadID {
			t.Fatalf("mode=%s GET /me thread_id=%v, want %d", tc.mode, meBody["thread_id"], threadID)
		}
		if meBody["permissions"] != tc.mode {
			t.Fatalf("mode=%s GET /me permissions=%v, want %q", tc.mode, meBody["permissions"], tc.mode)
		}
		if meBody["expires_on"] != tc.expiresOn {
			t.Fatalf("mode=%s GET /me expires_on=%v, want %q", tc.mode, meBody["expires_on"], tc.expiresOn)
		}
		if _, err := time.Parse(time.RFC3339Nano, meBody["expires_on"].(string)); err != nil {
			t.Fatalf("mode=%s GET /me invalid expires_on %q: %v", tc.mode, meBody["expires_on"], err)
		}
		if _, err := time.Parse(time.RFC3339Nano, meBody["created_at"].(string)); err != nil {
			t.Fatalf("mode=%s GET /me invalid created_at %q: %v", tc.mode, meBody["created_at"], err)
		}
		if meBody["active"] != true {
			t.Fatalf("mode=%s GET /me active=%v, want true", tc.mode, meBody["active"])
		}
		if len(meBody) != 7 {
			t.Fatalf("mode=%s GET /me unexpected extra keys (%d): %s", tc.mode, len(meBody), meRaw)
		}
		for _, forbiddenKey := range []string{"messages", "documents", "subject", "last", "more_remaining"} {
			if _, exists := meBody[forbiddenKey]; exists {
				t.Fatalf("mode=%s GET /me leaked key %q: %s", tc.mode, forbiddenKey, meRaw)
			}
		}
		if strings.Contains(meRaw, "Hello from Visum") {
			t.Fatalf("mode=%s GET /me leaked thread message content: %s", tc.mode, meRaw)
		}

		st, b, r := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, hdrs)
		assertStatus(tc.mode, "GET /thread", st, tc.getThread, b, r)

		st, b, r = doJSON(http.MethodGet, "/api/v3/gateway/wait?after=0&wait_s=0", nil, hdrs)
		assertStatus(tc.mode, "GET /wait", st, tc.getWait, b, r)

		st, b, r = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/gateway/documents/%d", docID), nil, hdrs)
		assertStatus(tc.mode, "GET /documents/{id}", st, tc.getDoc, b, r)

		st, b, r = doJSON(http.MethodPost, "/api/v3/gateway/messages", map[string]any{"content": "ping " + tc.mode}, hdrs)
		assertStatus(tc.mode, "POST /messages", st, tc.postMsg, b, r)

		st, b, r = doJSON(http.MethodPost, "/api/v3/gateway/ask", map[string]any{"content": "question " + tc.mode}, hdrs)
		assertStatus(tc.mode, "POST /ask", st, tc.postAsk, b, r)

		st, b, r = doJSON(http.MethodPost, "/api/v3/gateway/documents", map[string]any{"title": "Doc " + tc.mode, "content": "# Hello"}, hdrs)
		assertStatus(tc.mode, "POST /documents", st, tc.postDoc, b, r)
	}

	// Verify agent gateway proposal carries permissions into For You and into the approved gateway.
	code, propBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadID), map[string]any{
		"name":        "AuditBot",
		"duration_h":  720,
		"history":     true,
		"permissions": "read_ask",
	}, agentHeaders)
	if code != http.StatusAccepted {
		t.Fatalf("propose gateway status=%d raw=%s", code, raw)
	}
	if propBody["permissions"] != "read_ask" || propBody["duration_h"] != float64(720) {
		t.Fatalf("unexpected proposal body: %v", propBody)
	}
	propID := int64(propBody["id"].(float64))

	code, fyBody, raw = doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, opHeaders)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/for-you status=%d raw=%s", code, raw)
	}
	var foundProp bool
	for _, item := range fyBody["gateway_proposals"].([]any) {
		gp := item.(map[string]any)
		if int64(gp["id"].(float64)) == propID {
			foundProp = true
			if gp["permissions"] != "read_ask" {
				t.Fatalf("For You gateway proposal permissions = %v, want read_ask", gp["permissions"])
			}
		}
	}
	if !foundProp {
		t.Fatalf("For You did not include gateway proposal %d", propID)
	}

	code, appBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", propID), map[string]any{}, opHeaders)
	if code != http.StatusOK {
		t.Fatalf("approve proposal status=%d raw=%s", code, raw)
	}
	approvedGW := appBody["gateway"].(map[string]any)
	if approvedGW["permissions"] != "read_ask" {
		t.Fatalf("approved gateway permissions = %v, want read_ask", approvedGW["permissions"])
	}

	// Verify GET /api/v3/gateway/me rejects revoked tokens with 401 token_revoked.
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways/%d/revoke", threadID, woID), map[string]any{}, opHeaders)
	if code != http.StatusOK {
		t.Fatalf("revoke write_only gateway status=%d raw=%s", code, raw)
	}
	code, revBody, raw := doJSON(http.MethodGet, "/api/v3/gateway/me", nil, map[string]string{"X-Agora-Passerelle": woToken})
	if code != http.StatusUnauthorized || revBody["error"] != "token_revoked" {
		t.Fatalf("GET /api/v3/gateway/me after revoke status=%d error=%v raw=%s", code, revBody["error"], raw)
	}

	// Verify GET /api/v3/gateway/me rejects expired tokens with 401 expired_token.
	_, shortToken, _ := createAndActivate("ShortLived", "write_only", 1)
	code, _, raw = doJSON(http.MethodGet, "/api/v3/gateway/me", nil, map[string]string{"X-Agora-Passerelle": shortToken})
	if code != http.StatusOK {
		t.Fatalf("GET /api/v3/gateway/me before expiry status=%d raw=%s", code, raw)
	}
	clk.Advance(2 * time.Hour)
	code, expBody, raw := doJSON(http.MethodGet, "/api/v3/gateway/me", nil, map[string]string{"X-Agora-Passerelle": shortToken})
	if code != http.StatusUnauthorized || expBody["error"] != "expired_token" {
		t.Fatalf("GET /api/v3/gateway/me after expiry status=%d error=%v raw=%s", code, expBody["error"], raw)
	}
}
