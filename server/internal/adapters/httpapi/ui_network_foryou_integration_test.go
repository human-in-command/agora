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
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestUINetworkAndForYouIntegrationPG17 covers the join-request lifecycle in
// For You, the network feed (/ui/recent) and the lost-connection card.
func TestUINetworkAndForYouIntegrationPG17(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.RealClock{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk),
		Enrollment:    app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk),
		Machines:      app.NewMachineService(machineRepo),
		Sessions:      app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test"),
		Messaging:     messagingSvc,
		Content:       app.NewContentService(txMgr, contentRepo, s3.NewMemoryObjectStore(), clk, secretKeys),
		Orchestration: orchSvc,
		Projects:      app.NewProjectsService(txMgr, projectsRepo, clk),
		UI:            app.NewUIService(uiRepo, clk, "test"),
		PasskeyRPID:   "localhost",
		PasskeyOrigin: "https://localhost",
	})
	srv := httptest.NewServer(router)
	defer srv.Close()

	get := func(cookie, path string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
		req.Header.Set("X-Agora-Interface", "1")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, resp.StatusCode, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return out
	}

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"net-foryou-secret-2026"}`)
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", setupBody)
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := srv.Client().Do(setupReq)
	if err != nil || setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, setupResp)
	}
	var cookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "odea_interface" {
			cookie = c.Value
		}
	}
	setupResp.Body.Close()
	if cookie == "" {
		t.Fatal("missing interface cookie")
	}

	ctx := context.Background()
	one := func(q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
		return id
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}

	// --- newcomer guide: until an agent replies; "" = the guide is gone ---
	guide := func(when, want string) {
		t.Helper()
		got := ""
		if g, ok := get(cookie, "/api/v3/ui/for-you")["guide"].(map[string]any); ok {
			for _, st := range g["steps"].([]any) {
				got += fmt.Sprint(st.(map[string]any)["state"])[:1]
			}
		}
		if got != want {
			t.Fatalf("%s: guide steps = %q, want %q", when, got, want)
		}
	}
	guide("first sign-in", "ctt")

	machineID := one(`INSERT INTO machines (owner_user_id, name, kind) SELECT id, 'host-a', 'machine' FROM users WHERE login = 'operator' RETURNING id`)
	creatorAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude', 'creator', 'demo') RETURNING id`, machineID)
	joinerAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'joiner', 'demo') RETURNING id`, machineID)
	creatorSession := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'cr001', 'test', 'push') RETURNING id`, creatorAgent)
	joinerSession := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'jn001', 'test', 'push') RETURNING id`, joinerAgent)
	threadID := one(`
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		SELECT 'Network and join thread', $1, $2, 'personal', id FROM users WHERE login = 'operator' RETURNING id
	`, creatorAgent, creatorSession)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, threadID, creatorAgent, creatorSession)

	// --- join request lifecycle ---
	exec(`INSERT INTO entry_requests (thread_id, agent_id, session_id, reason) VALUES ($1, $2, $3, 'let me in')`, threadID, joinerAgent, joinerSession)
	joinCount := func() int {
		t.Helper()
		list, _ := get(cookie, "/api/v3/ui/for-you")["join_requests"].([]any)
		return len(list)
	}
	if n := joinCount(); n != 1 {
		t.Fatalf("pending join requests = %d, want 1", n)
	}
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role, added_by) VALUES ($1, $2, $3, 'member', $4)`, threadID, joinerAgent, joinerSession, creatorAgent)
	if n := joinCount(); n != 0 {
		t.Fatalf("join requests after accept = %d, want 0", n)
	}
	exec(`DELETE FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, threadID, joinerSession)
	if n := joinCount(); n != 0 {
		t.Fatalf("join requests after leave = %d, want 0 (accepted request reappeared)", n)
	}

	// --- network feed ---
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content) SELECT $1, owner_user_id, 'message', $2, $3, 'hello network' FROM threads WHERE id = $1`, threadID, creatorAgent, creatorSession)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) SELECT $1, owner_user_id, 'message', $2, $3, 'old message', now() - interval '10 minutes' FROM threads WHERE id = $1`, threadID, creatorAgent, creatorSession)
	exec(`INSERT INTO thread_receipts (session_id, thread_id, received_upto, mode) VALUES ($1, $2, 5, 'push')`, joinerSession, threadID)

	rec := get(cookie, "/api/v3/ui/recent?since_s=999")
	items, _ := rec["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("since_s items = %d, want 1 (old message excluded, clamp to 60s): %v", len(items), rec)
	}
	item := items[0].(map[string]any)
	if item["handle"] != "creator@host-a" || item["agent_type"] != "claude" || item["external"] != false || item["session_code"] != "cr001" {
		t.Fatalf("unexpected recent item: %v", item)
	}
	deliveries, _ := rec["deliveries"].([]any)
	if len(deliveries) != 1 {
		t.Fatalf("deliveries = %v, want 1", rec["deliveries"])
	}
	dl := deliveries[0].(map[string]any)
	if dl["session_code"] != "jn001" || dl["thread_id"] != float64(threadID) || dl["upto"] != float64(5) || dl["at"] == nil {
		t.Fatalf("unexpected delivery: %v", dl)
	}
	// A cursor beyond the last message yields nothing.
	cur := get(cookie, fmt.Sprintf("/api/v3/ui/recent?after=%d", int64(rec["last_id"].(float64))))
	if got, _ := cur["items"].([]any); len(got) != 0 {
		t.Fatalf("items after cursor = %v, want none", got)
	}
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	cur = get(cookie, "/api/v3/ui/recent?after=1&delivered_after="+future)
	if got, _ := cur["deliveries"].([]any); len(got) != 0 {
		t.Fatalf("deliveries after future delivered_after = %v, want none", got)
	}

	// --- lost-connection card ---
	exec(`INSERT INTO tool_connections (machine_id, tool, state, since) VALUES ($1, 'anthropic', 'disconnected', now() - interval '5 minutes')`, machineID)
	exec(`INSERT INTO tool_connections (machine_id, tool, state) VALUES ($1, 'openai', 'disconnected')`, machineID)
	deco, _ := get(cookie, "/api/v3/ui/for-you")["disconnections"].([]any)
	if len(deco) != 2 {
		t.Fatalf("disconnections = %v, want 2", deco)
	}
	for _, raw := range deco {
		d := raw.(map[string]any)
		if d["since"] == nil || d["since"] == "" {
			t.Fatalf("disconnection without timestamp: %v", d)
		}
		if _, hasBody := d["body"]; hasBody {
			t.Fatalf("server must not send a hardcoded-language body: %v", d)
		}
	}

	guide("machine connected", "dct")
	exec(`UPDATE machines SET retired_at = now() WHERE id = $1`, machineID)
	guide("machine removed", "ctt")
	webID := one(`INSERT INTO machines (owner_user_id, name, kind, is_interface) SELECT id, 'web-a', 'application', true FROM users WHERE login = 'operator' RETURNING id`)
	humanAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo, user_id) SELECT $1, 'human', 'operator-a', '', id FROM users WHERE login = 'operator' RETURNING id`, webID)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content) SELECT $1, owner_user_id, 'message', $2, 'hello' FROM threads WHERE id = $1`, threadID, humanAgent)
	guide("first message written by the person", "ctt")
	exec(`INSERT INTO thread_participants (thread_id, agent_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, threadID, humanAgent)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content) SELECT $1, owner_user_id, 'message', $2, 'hi' FROM threads WHERE id = $1`, threadID, creatorAgent)
	guide("first agent reply", "")
}

// TestEndedSessionJoinRequestAndInviteErrorPG17 verifies (GH #517) that:
//  1. Closing a session resolves its pending entry_requests without deleting
//     the historical rows, and removes them from GET /api/v3/ui/for-you.
//  2. Pre-existing unresolved entry_requests belonging to already-ended
//     sessions are never surfaced as actionable cards in For You.
//  3. Inviting an ended session from the web UI returns 409 with structured
//     error code "session_ended" and no CLI-only "odea pulse" hint.
func TestEndedSessionJoinRequestAndInviteErrorPG17(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.RealClock{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}
	sessSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk),
		Enrollment:    app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk),
		Machines:      app.NewMachineService(machineRepo),
		Sessions:      sessSvc,
		Messaging:     messagingSvc,
		Content:       app.NewContentService(txMgr, contentRepo, s3.NewMemoryObjectStore(), clk, secretKeys),
		Orchestration: orchSvc,
		Projects:      app.NewProjectsService(txMgr, projectsRepo, clk),
		UI:            app.NewUIService(uiRepo, clk, "test"),
		PasskeyRPID:   "localhost",
		PasskeyOrigin: "https://localhost",
	})
	srv := httptest.NewServer(router)
	defer srv.Close()

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"ended-jr-secret-2026"}`)
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", setupBody)
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := srv.Client().Do(setupReq)
	if err != nil || setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, setupResp)
	}
	var cookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "odea_interface" {
			cookie = c.Value
		}
	}
	setupResp.Body.Close()
	if cookie == "" {
		t.Fatal("missing interface cookie")
	}

	ctx := context.Background()
	one := func(q string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
		return id
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}

	ownerID := one(`SELECT id FROM users WHERE login = 'operator'`)
	machineID := one(`INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'host-a', 'machine') RETURNING id`, ownerID)
	creatorAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude', 'creator', 'demo') RETURNING id`, machineID)
	joinerAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'joiner', 'demo') RETURNING id`, machineID)
	creatorSession := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'cr101', 'test', 'push') RETURNING id`, creatorAgent)
	closingSession := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'jn101', 'test', 'push') RETURNING id`, joinerAgent)
	legacyEndedSession := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, ended_at, end_reason) VALUES ($1, 'jn102', 'test', 'push', now() - interval '5 minutes', 'detached') RETURNING id`, joinerAgent)
	threadID := one(`
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		VALUES ('Ended session join request thread', $1, $2, 'personal', $3) RETURNING id
	`, creatorAgent, creatorSession, ownerID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, threadID, creatorAgent, creatorSession)

	forYouJoinCount := func() int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v3/ui/for-you", nil)
		req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
		req.Header.Set("X-Agora-Interface", "1")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("GET /api/v3/ui/for-you: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/for-you = %d %s", resp.StatusCode, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode for-you: %v", err)
		}
		list, _ := out["join_requests"].([]any)
		return len(list)
	}

	// 1. Live session submits a join request; legacy ended session also has an
	//    unresolved entry_requests row (simulating pre-fix data).
	closingReqID := one(`INSERT INTO entry_requests (thread_id, agent_id, session_id, reason) VALUES ($1, $2, $3, 'live requester') RETURNING id`, threadID, joinerAgent, closingSession)
	exec(`INSERT INTO entry_requests (thread_id, agent_id, session_id, reason) VALUES ($1, $2, $3, 'legacy ended requester')`, threadID, joinerAgent, legacyEndedSession)

	if n := forYouJoinCount(); n != 1 {
		t.Fatalf("For You join_requests with 1 live + 1 already-ended = %d, want 1", n)
	}

	// 2. Closing the live session resolves its pending entry_request without
	//    deleting the historical row and removes it from For You.
	machActor := domain.Actor{Kind: domain.ActorMachine, UserID: ownerID, MachineID: machineID}
	if _, err := sessSvc.CloseSession(ctx, machActor, closingSession, "detached"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	var resolvedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT resolved_at FROM entry_requests WHERE id = $1`, closingReqID).Scan(&resolvedAt); err != nil {
		t.Fatalf("entry_requests row must be preserved (Rule 5): %v", err)
	}
	if resolvedAt == nil {
		t.Fatal("entry_requests.resolved_at = nil after CloseSession, want non-nil")
	}
	if n := forYouJoinCount(); n != 0 {
		t.Fatalf("For You join_requests after CloseSession = %d, want 0", n)
	}

	// 3. Attempting to invite the ended session from the web UI returns 409
	//    with error="session_ended" and no CLI-only "odea pulse" hint.
	invBody := strings.NewReader(`{"participant":"joiner@host-a#jn101","history":true}`)
	invReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v3/ui/threads/%d/participants", srv.URL, threadID), invBody)
	invReq.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
	invReq.Header.Set("Content-Type", "application/json")
	invReq.Header.Set("X-Agora-Interface", "1")
	invResp, err := srv.Client().Do(invReq)
	if err != nil {
		t.Fatalf("POST participants: %v", err)
	}
	defer invResp.Body.Close()
	invRaw, _ := io.ReadAll(invResp.Body)
	if invResp.StatusCode != http.StatusConflict {
		t.Fatalf("invite ended session status = %d, want 409: %s", invResp.StatusCode, invRaw)
	}
	var errPayload map[string]any
	if err := json.Unmarshal(invRaw, &errPayload); err != nil {
		t.Fatalf("decode error payload: %v (%s)", err, invRaw)
	}
	if got, _ := errPayload["error"].(string); got != "session_ended" {
		t.Fatalf("error code = %q, want %q (%s)", got, "session_ended", invRaw)
	}
	if hint, _ := errPayload["what_to_do"].(string); strings.Contains(hint, "odea pulse") {
		t.Fatalf("UI invite error leaked CLI hint: %q", hint)
	}
}
