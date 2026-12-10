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
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

func rtJSON(t *testing.T, srv *httptest.Server, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return resp, rawResp
}

type mutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *mutableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *mutableClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestSpawnAutoJoinBriefDeliveryAndSilentLaunchIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-spawn")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	workerCfg := app.DefaultWorkerConfig()
	workerCfg.SilentLaunchDelay = 90 * time.Second
	workerCfg.SilentLaunchWindow = 30 * time.Minute
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-spawn",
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

	// Setup admin + enroll machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "spawn-test-secret-code",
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

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation-1",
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

	appResp, appBody := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, map[string]string{
		"Cookie":            cookieHeader,
		"X-Agora-Interface": "1",
	})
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

	// Register an installation on workstation-1.
	instResp, instBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{"tool": "gemini", "version": "1.0.0", "provider": "google"},
		},
	}, machHeaders)
	if instResp.StatusCode != http.StatusOK {
		t.Fatalf("installations status=%d body=%s", instResp.StatusCode, string(instBody))
	}

	// Declare a parent requester session.
	parentResp, parentBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "claude-code",
		"adapter":     "claude-code",
		"name":        "coordinator",
		"repo":        "agora",
		"role":        "coordinator",
		"session_key": "parent-coord-key",
		"wake_mode":   "push",
	}, machHeaders)
	if parentResp.StatusCode != http.StatusOK {
		t.Fatalf("declare parent status=%d body=%s", parentResp.StatusCode, string(parentBody))
	}
	var parentOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(parentBody, &parentOut)
	parentHeaders := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", parentOut.SessionID),
	}

	ctx := context.Background()

	// =========================================================================
	// Case 1: Race Order A — actions/{id}/result arrives BEFORE DeclareSession.
	// Uses POST /api/v3/sessions/spawn with new_thread and brief.
	// =========================================================================
	spawnAResp, spawnABody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/spawn", map[string]any{
		"machine": "workstation-1",
		"tool":    "gemini",
		"because": "test",
		"role":    "worker-a",
		"brief":   "Please run the Order A verification task.",
		"new_thread": map[string]any{
			"subject": "Order A spawn test",
		},
	}, parentHeaders)
	if spawnAResp.StatusCode != http.StatusCreated {
		t.Fatalf("spawn A status=%d body=%s", spawnAResp.StatusCode, string(spawnABody))
	}
	var spawnAOut struct {
		ActionID       int64  `json:"action_id"`
		ThreadID       int64  `json:"thread_id"`
		BriefMessageID *int64 `json:"brief_message_id"`
		Action         struct {
			Parameters map[string]any `json:"parameters"`
		} `json:"action"`
	}
	_ = json.Unmarshal(spawnABody, &spawnAOut)
	if spawnAOut.ActionID <= 0 || spawnAOut.ThreadID <= 0 {
		t.Fatalf("spawn A missing action_id or thread_id: %s", string(spawnABody))
	}
	if spawnAOut.BriefMessageID == nil || *spawnAOut.BriefMessageID <= 0 {
		t.Fatalf("spawn A did not post brief_message_id: %s", string(spawnABody))
	}
	if gotInstr, _ := spawnAOut.Action.Parameters["instruction"].(string); gotInstr != "Please run the Order A verification task." {
		t.Fatalf("spawn A parameters.instruction = %q, want brief text", gotInstr)
	}
	if gotBriefID, ok := spawnAOut.Action.Parameters["brief_message_id"].(float64); !ok || int64(gotBriefID) != *spawnAOut.BriefMessageID {
		t.Fatalf("spawn A parameters.brief_message_id = %v, want %d", spawnAOut.Action.Parameters["brief_message_id"], *spawnAOut.BriefMessageID)
	}

	// Connector claims action A.
	claimAResp, claimABody := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=0", nil, machHeaders)
	if claimAResp.StatusCode != http.StatusOK {
		t.Fatalf("claim actions A status=%d body=%s", claimAResp.StatusCode, string(claimABody))
	}

	// Connector reports action A done with detail (NOT error) and session_key.
	resAResp, resABody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", spawnAOut.ActionID), map[string]any{
		"status": "done",
		"detail": "job gemini-order-a",
		"data": map[string]any{
			"session_key": "gemini-key-order-a",
			"job":         "job-a",
			"via":         "acp",
		},
	}, machHeaders)
	if resAResp.StatusCode != http.StatusOK {
		t.Fatalf("action result A status=%d body=%s", resAResp.StatusCode, string(resABody))
	}
	var resAOut struct {
		Action struct {
			Result map[string]any `json:"result"`
		} `json:"action"`
	}
	_ = json.Unmarshal(resABody, &resAOut)
	if gotDetail, _ := resAOut.Action.Result["detail"].(string); gotDetail != "job gemini-order-a" {
		t.Fatalf("action A result.detail = %q, want %q", gotDetail, "job gemini-order-a")
	}
	if _, hasErr := resAOut.Action.Result["error"]; hasErr {
		t.Fatalf("action A result unexpectedly set error=%v on status=done", resAOut.Action.Result["error"])
	}

	// Now spawned session A declares itself using ONLY session_key (no action_id).
	declAResp, declABody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"name":        "agora-gemini-a",
		"repo":        "agora",
		"session_key": "gemini-key-order-a",
		"wake_mode":   "push",
	}, machHeaders)
	if declAResp.StatusCode != http.StatusOK {
		t.Fatalf("declare A status=%d body=%s", declAResp.StatusCode, string(declABody))
	}
	var declAOut struct {
		SessionID int64  `json:"session_id"`
		Role      string `json:"role"`
	}
	_ = json.Unmarshal(declABody, &declAOut)
	if declAOut.Role != "worker-a" {
		t.Fatalf("session A role = %q, want %q (inherited from spawn)", declAOut.Role, "worker-a")
	}

	// Verify auto-join in thread_participants and joined system message.
	var partCountA int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2
	`, spawnAOut.ThreadID, declAOut.SessionID).Scan(&partCountA); err != nil || partCountA != 1 {
		t.Fatalf("Order A participant count = %d (err=%v), want 1", partCountA, err)
	}
	var joinContentA string
	if err := pool.QueryRow(ctx, `
		SELECT content FROM messages WHERE thread_id = $1 AND kind = 'system' AND event = 'joined' ORDER BY id DESC LIMIT 1
	`, spawnAOut.ThreadID).Scan(&joinContentA); err != nil {
		t.Fatalf("Order A missing joined system message: %v", err)
	}
	if !strings.HasPrefix(joinContentA, "joined: session spawned by ") {
		t.Fatalf("Order A joined message = %q, want prefix 'joined: session spawned by '", joinContentA)
	}

	// Verify connector delivery receives the brief message immediately for session A.
	claimDelivA, _ := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", declAOut.SessionID), map[string]any{
		"deliverer": "connector",
	}, machHeaders)
	if claimDelivA.StatusCode != http.StatusOK {
		t.Fatalf("claim delivery A status=%d", claimDelivA.StatusCode)
	}
	waitAResp, waitABody := rtJSON(t, srv, http.MethodPost, "/api/v3/connector/wait", map[string]any{
		"wait": 0,
		"sessions": []map[string]any{
			{"session_id": declAOut.SessionID},
		},
	}, machHeaders)
	if waitAResp.StatusCode != http.StatusOK {
		t.Fatalf("wait A status=%d body=%s", waitAResp.StatusCode, string(waitABody))
	}
	if !strings.Contains(string(waitABody), "Please run the Order A verification task.") {
		t.Fatalf("Order A connector/wait did not deliver brief message: %s", string(waitABody))
	}

	// =========================================================================
	// Case 2: Race Order B1 — DeclareSession (by session_key, NO action_id)
	// arrives BEFORE actions/{id}/result. Uses POST /api/v3/threads/{id}/launch.
	// =========================================================================
	spawnBResp, spawnBBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/launch", spawnAOut.ThreadID), map[string]any{
		"machine":     "workstation-1",
		"tool":        "gemini",
		"because":     "test",
		"role":        "worker-b1",
		"instruction": "Order B1 brief via instruction field.",
	}, parentHeaders)
	if spawnBResp.StatusCode != http.StatusCreated {
		t.Fatalf("spawn B1 status=%d body=%s", spawnBResp.StatusCode, string(spawnBBody))
	}
	var spawnBOut struct {
		ActionID       int64  `json:"action_id"`
		BriefMessageID *int64 `json:"brief_message_id"`
	}
	_ = json.Unmarshal(spawnBBody, &spawnBOut)
	if spawnBOut.BriefMessageID == nil || *spawnBOut.BriefMessageID <= 0 {
		t.Fatalf("spawn B1 missing brief_message_id: %s", string(spawnBBody))
	}

	// Connector claims action B1.
	_, _ = rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=0", nil, machHeaders)

	// Session B1 declares itself BEFORE actions/{id}/result arrives (no action_id).
	declBResp, declBBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"name":        "agora-gemini-b1",
		"repo":        "agora",
		"session_key": "gemini-key-order-b1",
		"wake_mode":   "push",
	}, machHeaders)
	if declBResp.StatusCode != http.StatusOK {
		t.Fatalf("declare B1 status=%d body=%s", declBResp.StatusCode, string(declBBody))
	}
	var declBOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declBBody, &declBOut)

	// Now connector posts actions/{id}/result with matching session_key.
	resBResp, resBBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", spawnBOut.ActionID), map[string]any{
		"status": "done",
		"detail": "job gemini-order-b1",
		"data": map[string]any{
			"session_key": "gemini-key-order-b1",
			"job":         "job-b1",
		},
	}, machHeaders)
	if resBResp.StatusCode != http.StatusOK {
		t.Fatalf("action result B1 status=%d body=%s", resBResp.StatusCode, string(resBBody))
	}

	// Verify session B1 was auto-joined immediately when actions/{id}/result arrived.
	var partCountB1 int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2
	`, spawnAOut.ThreadID, declBOut.SessionID).Scan(&partCountB1); err != nil || partCountB1 != 1 {
		t.Fatalf("Order B1 participant count = %d (err=%v), want 1", partCountB1, err)
	}
	var linkedTargetB1 *int64
	if err := pool.QueryRow(ctx, `SELECT target_session_id FROM actions WHERE id = $1`, spawnBOut.ActionID).Scan(&linkedTargetB1); err != nil || linkedTargetB1 == nil || *linkedTargetB1 != declBOut.SessionID {
		t.Fatalf("Order B1 action target_session_id = %v (err=%v), want %d", linkedTargetB1, err, declBOut.SessionID)
	}

	// =========================================================================
	// Case 3: Race Order B2 — DeclareSession WITH action_id arrives BEFORE
	// actions/{id}/result; result must preserve session_id!
	// =========================================================================
	spawnB2Resp, spawnB2Body := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", spawnAOut.ThreadID), map[string]any{
		"machine": "workstation-1",
		"tool":    "gemini",
		"because": "test",
		"role":    "worker-b2",
		"brief":   "Order B2 brief.",
	}, parentHeaders)
	if spawnB2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("spawn B2 status=%d body=%s", spawnB2Resp.StatusCode, string(spawnB2Body))
	}
	var spawnB2Out struct {
		ActionID int64 `json:"action_id"`
	}
	_ = json.Unmarshal(spawnB2Body, &spawnB2Out)
	_, _ = rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=0", nil, machHeaders)

	declB2Resp, declB2Body := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"name":        "agora-gemini-b2",
		"repo":        "agora",
		"session_key": "gemini-key-order-b2",
		"wake_mode":   "push",
		"action":      spawnB2Out.ActionID,
	}, machHeaders)
	if declB2Resp.StatusCode != http.StatusOK {
		t.Fatalf("declare B2 status=%d body=%s", declB2Resp.StatusCode, string(declB2Body))
	}
	var declB2Out struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declB2Body, &declB2Out)

	// Verify auto-join happened immediately on declaration, before result arrives.
	var partCountB2 int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2
	`, spawnAOut.ThreadID, declB2Out.SessionID).Scan(&partCountB2); err != nil || partCountB2 != 1 {
		t.Fatalf("Order B2 participant count = %d (err=%v), want 1", partCountB2, err)
	}

	// Now connector posts actions/{id}/result — session_id must be preserved in result.
	resB2Resp, resB2Body := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", spawnB2Out.ActionID), map[string]any{
		"status": "done",
		"detail": "job gemini-order-b2",
		"data": map[string]any{
			"session_key": "gemini-key-order-b2",
		},
	}, machHeaders)
	if resB2Resp.StatusCode != http.StatusOK {
		t.Fatalf("action result B2 status=%d body=%s", resB2Resp.StatusCode, string(resB2Body))
	}
	var resB2Out struct {
		Action struct {
			Result map[string]any `json:"result"`
		} `json:"action"`
	}
	_ = json.Unmarshal(resB2Body, &resB2Out)
	if sidVal, ok := resB2Out.Action.Result["session_id"].(float64); !ok || int64(sidVal) != declB2Out.SessionID {
		t.Fatalf("Order B2 result did not preserve session_id: %v", resB2Out.Action.Result)
	}

	// =========================================================================
	// Case 4: silent_launch worker MUST NOT false-alarm on A, B1, B2, OR an
	// unlinked done action whose result.session_key matches a declared session;
	// and MUST report a genuinely silent spawn action.
	// =========================================================================
	// Simulate an unlinked legacy done action whose session_key matches session A.
	var instID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM installations WHERE tool = 'gemini' LIMIT 1`).Scan(&instID); err != nil {
		t.Fatalf("lookup installation: %v", err)
	}
	var legacyActionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_installation_id, requester_kind, requester_handle,
			origin_thread_id, depth, state, parameters, result, requested_at, finished_at
		)
		VALUES (
			'agora/host.session.spawn', $1, 'agent', 'coordinator@workstation-1',
			$2, 1, 'done', '{"tool":"gemini"}'::jsonb,
			'{"session_key":"gemini-key-order-a","detail":"job legacy"}'::jsonb,
			$3, $3
		)
		RETURNING id
	`, instID, spawnAOut.ThreadID, clk.Now()).Scan(&legacyActionID); err != nil {
		t.Fatalf("insert legacy action: %v", err)
	}

	// Advance clock by 2 minutes (> 90s SilentLaunchDelay).
	clk.Advance(2 * time.Minute)

	reported, err := workerSvc.RunSilentLaunchTick(ctx)
	if err != nil {
		t.Fatalf("RunSilentLaunchTick failed: %v", err)
	}
	if reported != 0 {
		t.Fatalf("RunSilentLaunchTick reported %d silent launches, want 0 (all sessions declared!)", reported)
	}

	// Now insert a genuinely silent done spawn action (unknown session_key) and verify it IS reported once.
	var silentActionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_installation_id, requester_kind, requester_handle,
			origin_thread_id, depth, state, parameters, result, requested_at, finished_at
		)
		VALUES (
			'agora/host.session.spawn', $1, 'agent', 'coordinator@workstation-1',
			$2, 1, 'done', '{"tool":"gemini"}'::jsonb,
			'{"session_key":"never-declared-key","detail":"job silent"}'::jsonb,
			$3, $3
		)
		RETURNING id
	`, instID, spawnAOut.ThreadID, clk.Now().Add(-2*time.Minute)).Scan(&silentActionID); err != nil {
		t.Fatalf("insert silent action: %v", err)
	}

	reported, err = workerSvc.RunSilentLaunchTick(ctx)
	if err != nil {
		t.Fatalf("RunSilentLaunchTick (genuine silent) failed: %v", err)
	}
	if reported != 1 {
		t.Fatalf("RunSilentLaunchTick reported %d, want 1 for genuinely silent action #%d", reported, silentActionID)
	}

	// Verify ports.Clock interface satisfaction at compile time.
	var _ ports.Clock = clk
}
