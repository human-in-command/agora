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

// TestTransitiveThreadActivityInListAndForYouPG17 verifies server-side direct
// and transitive working-agent detection across GET /api/v3/threads,
// GET /api/v3/ui/for-you, and GET /api/v3/activity, including spawned child
// and grandchild sessions, session-code isolation, agent-level participants,
// presence/pulse states, and idle transitions.
func TestTransitiveThreadActivityInListAndForYouPG17(t *testing.T) {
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
		Ephemeral:     ephemeral,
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

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"activity-test-secret-2026"}`)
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

	var userID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users ORDER BY id ASC LIMIT 1`).Scan(&userID); err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	machID := one(`INSERT INTO machines (name, kind, owner_user_id) VALUES ('worker-box', 'machine', $1) RETURNING id`, userID)
	humanAgentID := one(`INSERT INTO agents (name, machine_id, agent_type, repo, user_id) VALUES ('operator', $1, 'human', 'aucun', $2) RETURNING id`, machID, userID)
	agentDirect := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('alpha', $1, 'codex', 'repo-a') RETURNING id`, machID)
	agentParent := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('orchestrator', $1, 'gemini', 'repo-b') RETURNING id`, machID)
	agentChild := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('builder', $1, 'claude-code', 'repo-b') RETURNING id`, machID)
	agentGrandchild := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('tester', $1, 'codex', 'repo-b') RETURNING id`, machID)
	agentShared := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('shared-cli', $1, 'codex', 'repo-c') RETURNING id`, machID)

	// Sessions
	sessDirect := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'dir01', 'Direct Worker', 'codex', 'push') RETURNING id`, agentDirect)
	sessParent1 := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'par01', 'Lead One', 'gemini', 'push') RETURNING id`, agentParent)
	sessChild1 := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'chi01', 'Child Worker', 'claude-code', 'push') RETURNING id`, agentChild)
	sessParent2 := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'par02', 'Lead Two', 'gemini', 'push') RETURNING id`, agentParent)
	sessChild2 := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'chi02', 'Mid Worker', 'claude-code', 'push') RETURNING id`, agentChild)
	sessGrandchild := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'gch01', 'Grandchild Worker', 'codex', 'push') RETURNING id`, agentGrandchild)
	sessIsoIdle := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'iso01', 'Idle Peer', 'codex', 'push') RETURNING id`, agentShared)
	sessIsoBusy := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'iso02', 'Busy Peer', 'codex', 'push') RETURNING id`, agentShared)
	sessBgOnly := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'bgj01', 'Bg Watcher', 'claude-code', 'push') RETURNING id`, agentChild)
	sessBothWork := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'bth01', 'Active Coder', 'codex', 'push') RETURNING id`, agentDirect)
	sessBothBg := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'bth02', 'Log Tailer', 'claude-code', 'push') RETURNING id`, agentChild)

	// Spawn hierarchy:
	// 1) sessParent1 -> sessChild1 (linked via target_session_id)
	exec(`
		INSERT INTO actions (type, target_session_id, requester_kind, requester_agent_id, requester_session_id, requester_handle, depth, state)
		VALUES ('launch', $1, 'agent', $2, $3, 'orchestrator@worker-box', 1, 'done')
	`, sessChild1, agentParent, sessParent1)
	// 2) sessParent2 -> sessChild2 -> sessGrandchild (grandchild linked via result.session_id)
	exec(`
		INSERT INTO actions (type, target_session_id, requester_kind, requester_agent_id, requester_session_id, requester_handle, depth, state)
		VALUES ('launch', $1, 'agent', $2, $3, 'orchestrator@worker-box', 1, 'done')
	`, sessChild2, agentParent, sessParent2)
	exec(`
		INSERT INTO actions (type, target_session_id, requester_kind, requester_agent_id, requester_session_id, requester_handle, depth, state, result)
		VALUES ('launch', $1, 'agent', $2, $3, 'builder@worker-box', 2, 'done', $4::jsonb)
	`, sessChild2, agentChild, sessChild2, fmt.Sprintf(`{"session_id": %d}`, sessGrandchild))

	// Threads (all personal & open for operator)
	thDirect := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Direct working thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thChild := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Parent with busy child', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thGrandchild := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Parent with busy grandchild', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thIsoIdle := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Isolated idle session thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thIsoBusy := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Isolated busy session thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thAgentLevel := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Agent-scoped participant thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thBgOnly := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Background job only thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thBoth := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Working and background job thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)

	addPart := func(tid, aid int64, sid *int64, role string) {
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, $4)`, tid, aid, sid, role)
	}
	for _, tid := range []int64{thDirect, thChild, thGrandchild, thIsoIdle, thIsoBusy, thAgentLevel, thBgOnly, thBoth} {
		addPart(tid, humanAgentID, nil, "creator")
	}
	addPart(thDirect, agentDirect, &sessDirect, "member")
	addPart(thChild, agentParent, &sessParent1, "member")
	addPart(thGrandchild, agentParent, &sessParent2, "member")
	addPart(thIsoIdle, agentShared, &sessIsoIdle, "member")
	addPart(thIsoBusy, agentShared, &sessIsoBusy, "member")
	// Agent-scoped participant without #<code> (session_id IS NULL)
	addPart(thAgentLevel, agentShared, nil, "member")
	addPart(thBgOnly, agentChild, &sessBgOnly, "member")
	addPart(thBoth, agentDirect, &sessBothWork, "member")
	addPart(thBoth, agentChild, &sessBothBg, "member")

	// Set live ephemeral presences:
	now := clk.Now().UTC()
	setPres := func(p ports.SessionPresence) {
		t.Helper()
		if err := ephemeral.UpsertPresence(ctx, p, 5*time.Minute); err != nil {
			t.Fatalf("upsert presence %d: %v", p.SessionID, err)
		}
	}
	setPres(ports.SessionPresence{
		SessionID:     sessDirect,
		LastSeenAt:    now,
		ActivityState: "working",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessParent1,
		LastSeenAt:    now,
		ActivityState: "idle",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessChild1,
		LastSeenAt:    now,
		ActivityState: "working",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessParent2,
		LastSeenAt:    now,
		ActivityState: "idle",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessChild2,
		LastSeenAt:    now,
		ActivityState: "idle",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:  sessGrandchild,
		LastSeenAt: now,
		Presence:   "busy",
		PresenceAt: &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessIsoIdle,
		LastSeenAt:    now,
		ActivityState: "idle",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:   sessIsoBusy,
		LastSeenAt:  now,
		PulseState:  "alive_busy",
		LastPulseAt: &now,
	})
	setPres(ports.SessionPresence{
		SessionID:      sessBgOnly,
		LastSeenAt:     now,
		ActivityState:  "idle",
		ActivityDetail: "job de fond",
		ActivityAt:     &now,
	})
	setPres(ports.SessionPresence{
		SessionID:     sessBothWork,
		LastSeenAt:    now,
		ActivityState: "working",
		ActivityAt:    &now,
	})
	setPres(ports.SessionPresence{
		SessionID:      sessBothBg,
		LastSeenAt:     now,
		ActivityState:  "idle",
		ActivityDetail: "background job",
		ActivityAt:     &now,
	})

	// Helper to index thread maps by ID field.
	indexByID := func(raw any, idKey string) map[int64]map[string]any {
		t.Helper()
		list, ok := raw.([]any)
		if !ok {
			t.Fatalf("expected array, got %T", raw)
		}
		out := make(map[int64]map[string]any, len(list))
		for _, item := range list {
			m, _ := item.(map[string]any)
			if idVal, ok := m[idKey].(float64); ok {
				out[int64(idVal)] = m
			}
		}
		return out
	}

	assertThreadState := func(source string, byID map[int64]map[string]any, tid int64, wantWorking bool, wantVia string) {
		t.Helper()
		m, ok := byID[tid]
		if !ok {
			t.Fatalf("%s: missing thread %d", source, tid)
		}
		gotWorking, _ := m["has_working_agent"].(bool)
		if gotWorking != wantWorking {
			t.Fatalf("%s: thread %d has_working_agent = %v, want %v (entry=%v)", source, tid, gotWorking, wantWorking, m)
		}
		gotVia, _ := m["working_via"].(string)
		if gotVia != wantVia {
			t.Fatalf("%s: thread %d working_via = %q, want %q (entry=%v)", source, tid, gotVia, wantVia, m)
		}
	}

	assertBgJobState := func(source string, byID map[int64]map[string]any, tid int64, wantBg bool, wantAgent string) {
		t.Helper()
		m, ok := byID[tid]
		if !ok {
			t.Fatalf("%s: missing thread %d", source, tid)
		}
		gotBg, _ := m["has_background_job"].(bool)
		if gotBg != wantBg {
			t.Fatalf("%s: thread %d has_background_job = %v, want %v (entry=%v)", source, tid, gotBg, wantBg, m)
		}
		if wantAgent != "" {
			rawAgents, _ := m["background_job_agents"].([]any)
			found := false
			for _, a := range rawAgents {
				if s, _ := a.(string); s == wantAgent {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s: thread %d background_job_agents = %v, want %q", source, tid, rawAgents, wantAgent)
			}
		}
	}

	// 1. Check GET /api/v3/threads
	threadsResp := get(cookie, "/api/v3/threads?state=open&limit=50")
	threadsByID := indexByID(threadsResp["items"], "id")
	assertThreadState("GET /api/v3/threads", threadsByID, thDirect, true, "")
	assertThreadState("GET /api/v3/threads", threadsByID, thChild, true, "Child Worker")
	assertThreadState("GET /api/v3/threads", threadsByID, thGrandchild, true, "Grandchild Worker")
	assertThreadState("GET /api/v3/threads", threadsByID, thIsoIdle, false, "")
	assertThreadState("GET /api/v3/threads", threadsByID, thIsoBusy, true, "")
	assertThreadState("GET /api/v3/threads", threadsByID, thAgentLevel, true, "")
	assertThreadState("GET /api/v3/threads", threadsByID, thBgOnly, false, "")
	assertBgJobState("GET /api/v3/threads", threadsByID, thBgOnly, true, "Bg Watcher")
	assertThreadState("GET /api/v3/threads", threadsByID, thBoth, true, "")
	assertBgJobState("GET /api/v3/threads", threadsByID, thBoth, true, "Log Tailer")

	// 2. Check GET /api/v3/ui/for-you
	forYouResp := get(cookie, "/api/v3/ui/for-you")
	fyByID := indexByID(forYouResp["threads"], "thread_id")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thDirect, true, "")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thChild, true, "Child Worker")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thGrandchild, true, "Grandchild Worker")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thIsoIdle, false, "")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thIsoBusy, true, "")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thAgentLevel, true, "")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thBgOnly, false, "")
	assertBgJobState("GET /api/v3/ui/for-you", fyByID, thBgOnly, true, "Bg Watcher")
	assertThreadState("GET /api/v3/ui/for-you", fyByID, thBoth, true, "")
	assertBgJobState("GET /api/v3/ui/for-you", fyByID, thBoth, true, "Log Tailer")

	// 3. Check GET /api/v3/activity working_threads
	actResp := get(cookie, "/api/v3/activity")
	wt, ok := actResp["working_threads"].(map[string]any)
	if !ok {
		t.Fatalf("GET /api/v3/activity missing working_threads map: %v", actResp)
	}
	for _, tid := range []int64{thDirect, thChild, thGrandchild, thIsoBusy, thAgentLevel, thBoth} {
		entry, exists := wt[fmt.Sprintf("%d", tid)].(map[string]any)
		if !exists || entry["has_working_agent"] != true {
			t.Fatalf("GET /api/v3/activity working_threads missing active working thread %d: %v", tid, wt)
		}
	}
	bgEntry, bgExists := wt[fmt.Sprintf("%d", thBgOnly)].(map[string]any)
	if !bgExists || bgEntry["has_working_agent"] != false || bgEntry["has_background_job"] != true {
		t.Fatalf("GET /api/v3/activity working_threads bg-only thread %d = %v, want has_working_agent=false, has_background_job=true", thBgOnly, bgEntry)
	}
	if _, exists := wt[fmt.Sprintf("%d", thIsoIdle)]; exists {
		t.Fatalf("GET /api/v3/activity working_threads must NOT include isolated idle thread %d", thIsoIdle)
	}

	// 4. Transition child1 to idle -> thChild must clear in both /threads and /ui/for-you.
	setPres(ports.SessionPresence{
		SessionID:     sessChild1,
		LastSeenAt:    now,
		ActivityState: "idle",
		ActivityAt:    &now,
	})
	threadsAfter := indexByID(get(cookie, "/api/v3/threads?state=open&limit=50")["items"], "id")
	assertThreadState("GET /api/v3/threads after idle", threadsAfter, thChild, false, "")
	fyAfter := indexByID(get(cookie, "/api/v3/ui/for-you")["threads"], "thread_id")
	assertThreadState("GET /api/v3/ui/for-you after idle", fyAfter, thChild, false, "")
}

// TestTransitiveWorkingNoSidewaysPG17 verifies that the working-agent indicator
// never spreads sideways through an open thread without a human (two idle peers
// sharing a liaison thread stay dark), while an explicit refers_to chain still
// lights the parent thread of a working sub-thread without any spawn link.
func TestTransitiveWorkingNoSidewaysPG17(t *testing.T) {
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
		Ephemeral:     ephemeral,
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

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"no-sideways-test-secret-2026"}`)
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

	var userID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users ORDER BY id ASC LIMIT 1`).Scan(&userID); err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	machID := one(`INSERT INTO machines (name, kind, owner_user_id) VALUES ('no-sideways-box', 'machine', $1) RETURNING id`, userID)
	humanAgentID := one(`INSERT INTO agents (name, machine_id, agent_type, repo, user_id) VALUES ('operator', $1, 'human', 'aucun', $2) RETURNING id`, machID, userID)
	agentA := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('assistant-a', $1, 'gemini', 'repo-a') RETURNING id`, machID)
	agentB := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('po-b', $1, 'gemini', 'repo-b') RETURNING id`, machID)
	agentWorkerB := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('worker-b', $1, 'claude-code', 'repo-b') RETURNING id`, machID)
	agentPeerC := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('peer-c', $1, 'codex', 'repo-b') RETURNING id`, machID)
	agentSub := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('sub-worker', $1, 'codex', 'repo-c') RETURNING id`, machID)

	// Sessions: A and B idle; workerB (spawned by B) working; subWorker working.
	sessA := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'asa01', 'Assistant A', 'gemini', 'push') RETURNING id`, agentA)
	sessB := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'bsb01', 'PO B', 'gemini', 'push') RETURNING id`, agentB)
	sessWorkerB := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'bwr01', 'Worker B', 'claude-code', 'push') RETURNING id`, agentWorkerB)
	sessSub := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'csw01', 'Sub Worker', 'codex', 'push') RETURNING id`, agentSub)
	sessPeerC := one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode) VALUES ($1, 'cpc01', 'Idle Peer C', 'codex', 'push') RETURNING id`, agentPeerC)

	// B spawned its worker: spawn chain workerB -> sessB.
	exec(`
		INSERT INTO actions (type, target_session_id, requester_kind, requester_agent_id, requester_session_id, requester_handle, depth, state)
		VALUES ('launch', $1, 'agent', $2, $3, 'po-b@no-sideways-box', 1, 'done')
	`, sessWorkerB, agentB, sessB)

	// Threads.
	thHumanA := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Human thread of A', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thHumanB := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Human thread of B', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thHumanC := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Human thread of C', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	// Liaison thread with NO human and no spawn / refers_to link between A and B.
	thLiaison := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Agent liaison', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thWorkB := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Worker B thread', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	// refers_to chain: thSub refers to thParent, no spawn link anywhere.
	thParent := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ('Referred parent', $1, 'open', 'personal', $2) RETURNING id`, humanAgentID, userID)
	thSub := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id, refers_to) VALUES ('Referring sub-thread', $1, 'open', 'personal', $2, $3) RETURNING id`, humanAgentID, userID, thParent)

	addPart := func(tid, aid int64, sid *int64, role string) {
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, $4)`, tid, aid, sid, role)
	}
	for _, tid := range []int64{thHumanA, thHumanB, thHumanC, thParent} {
		addPart(tid, humanAgentID, nil, "creator")
	}
	addPart(thHumanA, agentA, &sessA, "member")
	addPart(thHumanB, agentB, &sessB, "member")
	addPart(thHumanC, agentPeerC, &sessPeerC, "member")
	// Liaison: both agents, no human participant.
	addPart(thLiaison, agentA, &sessA, "member")
	addPart(thLiaison, agentB, &sessB, "member")
	// Worker thread: the spawned worker plus an idle peer, no human.
	addPart(thWorkB, agentWorkerB, &sessWorkerB, "member")
	addPart(thWorkB, agentPeerC, &sessPeerC, "member")
	// Sub-thread: only the sub worker, no human; refers_to = thParent above.
	addPart(thSub, agentSub, &sessSub, "member")

	// Presences: A and B idle, workerB and subWorker working.
	now := clk.Now().UTC()
	setPres := func(p ports.SessionPresence) {
		t.Helper()
		if err := ephemeral.UpsertPresence(ctx, p, 5*time.Minute); err != nil {
			t.Fatalf("upsert presence %d: %v", p.SessionID, err)
		}
	}
	for _, sid := range []int64{sessA, sessB, sessPeerC} {
		setPres(ports.SessionPresence{SessionID: sid, LastSeenAt: now, ActivityState: "idle", ActivityAt: &now})
	}
	for _, sid := range []int64{sessWorkerB, sessSub} {
		setPres(ports.SessionPresence{SessionID: sid, LastSeenAt: now, ActivityState: "working", ActivityAt: &now})
	}

	working := func(tid int64) (bool, string) {
		t.Helper()
		resp := get(cookie, "/api/v3/activity")
		wt, ok := resp["working_threads"].(map[string]any)
		if !ok {
			t.Fatalf("GET /api/v3/activity missing working_threads map: %v", resp)
		}
		entry, exists := wt[fmt.Sprintf("%d", tid)].(map[string]any)
		if !exists {
			return false, ""
		}
		has, _ := entry["has_working_agent"].(bool)
		via, _ := entry["via"].(string)
		return has, via
	}

	// The worker lights its own thread and, through the spawn chain, every open thread of
	// its spawning parent B: the human thread of B and the liaison thread B shares.
	if has, _ := working(thWorkB); !has {
		t.Fatalf("thread %d (worker B) must have has_working_agent = true", thWorkB)
	}
	if has, via := working(thHumanB); !has || via == "" {
		t.Fatalf("thread %d (human thread of B) must have has_working_agent = true via the spawn chain, got via=%q", thHumanB, via)
	}
	if has, via := working(thLiaison); !has || via == "" {
		t.Fatalf("thread %d (agent liaison) must have has_working_agent = true via B's spawn chain, got via=%q", thLiaison, via)
	}
	// Sideways leak: neither A (idle peer on the liaison thread) nor C (idle peer on the
	// worker thread itself) may see its own human thread light up.
	if has, _ := working(thHumanA); has {
		t.Fatalf("thread %d (human thread of A) must keep has_working_agent = false: no sideways leak through the humanless liaison thread", thHumanA)
	}
	if has, _ := working(thHumanC); has {
		t.Fatalf("thread %d (human thread of C) must keep has_working_agent = false: no sideways leak from the idle peer of the worker thread", thHumanC)
	}

	// refers_to chain: the working sub-thread lights its parent, without any spawn link.
	if has, via := working(thParent); !has || via == "" {
		t.Fatalf("thread %d (referred parent) must have has_working_agent = true via the refers_to chain, got via=%q", thParent, via)
	}
}
