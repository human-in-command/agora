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

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestUIOverviewNeverEvictsOpenThreadsPG17 verifies that recently closed or archived threads
// never evict older open threads from GET /api/v3/ui/overview, that active wakeups are preserved
// on open threads, and that recent/messages_total counters respect the 10-minute recent cutoff.
func TestUIOverviewNeverEvictsOpenThreadsPG17(t *testing.T) {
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

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"overview-open-threads-2026"}`)
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", setupBody)
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := srv.Client().Do(setupReq)
	if err != nil || setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %v %v", err, setupResp)
	}
	var cookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" {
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

	machineID := one(`INSERT INTO machines (owner_user_id, name, kind) SELECT id, 'host-a', 'machine' FROM users WHERE login = 'operator' RETURNING id`)
	agentID := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'worker-claude', 'core-repo') RETURNING id`, machineID)
	sessID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'wk001', 'test', 'push') RETURNING id`, agentID)

	// Seed 60 recently closed threads (more recent than the open threads, exceeding the old LIMIT 50).
	for i := 1; i <= 60; i++ {
		tid := one(`
			INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
			SELECT $1, 'closed', now() - ($2 * interval '10 seconds'), $3, $4, 'personal', id
			FROM users WHERE login = 'operator'
			RETURNING id
		`, fmt.Sprintf("Closed thread %02d", i), i, agentID, sessID)
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, tid, agentID, sessID)
	}

	// Seed 2 recently archived threads that must not be returned or crowd open threads.
	archivedIDs := make(map[int64]bool, 2)
	for i := 1; i <= 2; i++ {
		tid := one(`
			INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
			SELECT $1, 'archived', now() - interval '1 minute', $2, $3, 'personal', id
			FROM users WHERE login = 'operator'
			RETURNING id
		`, fmt.Sprintf("Archived thread %d", i), agentID, sessID)
		archivedIDs[tid] = true
	}

	// Seed 5 older open threads with active wakeups.
	openIDs := make([]int64, 0, 5)
	for i := 1; i <= 5; i++ {
		tid := one(`
			INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
			SELECT $1, 'open', now() - interval '2 hours' - ($2 * interval '1 minute'), $3, $4, 'personal', id
			FROM users WHERE login = 'operator'
			RETURNING id
		`, fmt.Sprintf("Open thread %d", i), i, agentID, sessID)
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, tid, agentID, sessID)
		exec(`
			INSERT INTO wakeups (thread_id, number, body, first_fire_at, ends_at, next_fire_at, set_by_agent, set_by_session, state)
			VALUES ($1, 1, $2, now() + interval '1 hour', now() + interval '1 hour', now() + interval '1 hour', $3, $4, 'active')
		`, tid, fmt.Sprintf("Follow-up %d", i), agentID, sessID)
		openIDs = append(openIDs, tid)
	}

	// Open thread 0: 1 message outside the 3h window (5h ago) + 1 message inside 3h window but outside 10m recent cutoff (45m ago).
	exec(`
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		SELECT $1, owner_user_id, 'message', $2, $3, 'old message', now() - interval '5 hours' FROM threads WHERE id = $1
	`, openIDs[0], agentID, sessID)
	exec(`
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		SELECT $1, owner_user_id, 'message', $2, $3, 'window message', now() - interval '45 minutes' FROM threads WHERE id = $1
	`, openIDs[0], agentID, sessID)

	// Open thread 1: 1 message within the 10-minute recent window (2m ago).
	exec(`
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		SELECT $1, owner_user_id, 'message', $2, $3, 'fresh message', now() - interval '2 minutes' FROM threads WHERE id = $1
	`, openIDs[1], agentID, sessID)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v3/ui/overview?window_h=3", nil)
	req.AddCookie(&http.Cookie{Name: "agora_interface", Value: cookie})
	req.Header.Set("X-Agora-Interface", "1")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /api/v3/ui/overview: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/overview = %d %s", resp.StatusCode, raw)
	}

	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	windowObj, _ := out["window"].(map[string]any)
	rawThreads, _ := windowObj["threads"].([]any)

	byID := make(map[int64]map[string]any, len(rawThreads))
	closedCount := 0
	for _, rt := range rawThreads {
		th := rt.(map[string]any)
		id := int64(th["id"].(float64))
		byID[id] = th
		if archivedIDs[id] {
			t.Errorf("archived thread %d was unexpectedly returned in overview", id)
		}
		if st, _ := th["state"].(string); st == "closed" {
			closedCount++
		}
	}

	if closedCount != 60 {
		t.Errorf("closed thread count = %d, want 60", closedCount)
	}

	for idx, oid := range openIDs {
		th, ok := byID[oid]
		if !ok {
			t.Fatalf("open thread %d (index %d) was evicted from /api/v3/ui/overview", oid, idx)
		}
		if st, _ := th["state"].(string); st != "open" {
			t.Errorf("thread %d state = %q, want open", oid, st)
		}
		nw, ok := th["next_wakeup"].(map[string]any)
		if !ok || nw == nil {
			t.Errorf("open thread %d missing next_wakeup", oid)
			continue
		}
		if at, _ := nw["at"].(string); at == "" {
			t.Errorf("open thread %d next_wakeup.at is empty", oid)
		}
		wantBody := fmt.Sprintf("Follow-up %d", idx+1)
		if body, _ := nw["body"].(string); body != wantBody {
			t.Errorf("open thread %d next_wakeup.body = %q, want %q", oid, body, wantBody)
		}
	}

	// Verify recent vs window messages vs total messages parity on open thread 0.
	th0 := byID[openIDs[0]]
	if got := int(th0["messages"].(float64)); got != 1 {
		t.Errorf("open thread 0 messages = %d, want 1", got)
	}
	if got := int(th0["messages_total"].(float64)); got != 2 {
		t.Errorf("open thread 0 messages_total = %d, want 2", got)
	}
	if got := int(th0["recent"].(float64)); got != 0 {
		t.Errorf("open thread 0 recent = %d, want 0 (message is 45m old)", got)
	}
	th0Sessions, _ := th0["sessions"].([]any)
	if len(th0Sessions) != 1 {
		t.Fatalf("open thread 0 sessions len = %d, want 1", len(th0Sessions))
	}
	if got := int(th0Sessions[0].(map[string]any)["recent"].(float64)); got != 0 {
		t.Errorf("open thread 0 session recent = %d, want 0", got)
	}

	// Verify fresh message within 10m cutoff on open thread 1.
	th1 := byID[openIDs[1]]
	if got := int(th1["messages"].(float64)); got != 1 {
		t.Errorf("open thread 1 messages = %d, want 1", got)
	}
	if got := int(th1["recent"].(float64)); got != 1 {
		t.Errorf("open thread 1 recent = %d, want 1", got)
	}
	th1Sessions, _ := th1["sessions"].([]any)
	if len(th1Sessions) != 1 {
		t.Fatalf("open thread 1 sessions len = %d, want 1", len(th1Sessions))
	}
	if got := int(th1Sessions[0].(map[string]any)["recent"].(float64)); got != 1 {
		t.Errorf("open thread 1 session recent = %d, want 1", got)
	}
}
