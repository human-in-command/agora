package httpapi_test

import (
	"context"
	"encoding/json"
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

// TestUISessionRepoResolutionPG17 verifies how UI overview and For You resolve
// the repository name for repo-scoped agents vs legacy generic agents.
func TestUISessionRepoResolutionPG17(t *testing.T) {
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
		req.AddCookie(&http.Cookie{Name: "agora_interface", Value: cookie})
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

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"repo-resolution-secret-2026"}`)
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

	// 1. Repo-scoped agent (name != agent_type) with a subdirectory in cwd.
	scopedAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'alpha-app-claude', 'alpha-app') RETURNING id`, machineID)
	scopedSess := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, cwd, repo_root) VALUES ($1, 'sc001', 'test', 'push', '/home/dev/pro/alpha_app/scripts', '/home/dev/pro/alpha_app') RETURNING id`, scopedAgent)

	// 2. Legacy generic agent (name == agent_type) with repo_root and subdirectory cwd.
	legacyAgent := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'claude-code', 'other') RETURNING id`, machineID)
	legacyRootSess := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, cwd, repo_root) VALUES ($1, 'lg001', 'test', 'push', '/home/dev/pro/alpha_app/scripts', '/home/dev/pro/alpha_app') RETURNING id`, legacyAgent)

	// 3. Legacy generic agent with empty repo_root falling back to cwd basename.
	legacyCwdSess := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, cwd, repo_root) VALUES ($1, 'lg002', 'test', 'push', '/home/dev/pro/myproj', '') RETURNING id`, legacyAgent)

	wantByCode := map[string]string{
		"sc001": "alpha-app",
		"lg001": "alpha_app",
		"lg002": "myproj",
	}

	// Seed context metrics for all 3 sessions so they appear in For You context_sessions.
	for _, sid := range []int64{scopedSess, legacyRootSess, legacyCwdSess} {
		exec(`
			INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at, measured_for)
			VALUES ($1, 150000, 200000, 'fill', 'ok', now(), now())
		`, sid)
	}

	// Seed a thread with messages from all 3 sessions (for For You open_threads excerpts)
	// and a second thread with join requests from all 3 sessions (for For You join_requests).
	threadID := one(`
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		SELECT 'Repo resolution thread', $1, $2, 'personal', id FROM users WHERE login = 'operator' RETURNING id
	`, scopedAgent, scopedSess)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, threadID, scopedAgent, scopedSess)
	for _, m := range []struct {
		agentID int64
		sessID  int64
		body    string
	}{
		{scopedAgent, scopedSess, "hello from scoped"},
		{legacyAgent, legacyRootSess, "hello from legacy root"},
		{legacyAgent, legacyCwdSess, "hello from legacy cwd"},
	} {
		exec(`
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content)
			SELECT $1, owner_user_id, 'message', $2, $3, $4 FROM threads WHERE id = $1
		`, threadID, m.agentID, m.sessID, m.body)
	}

	joinThreadID := one(`
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		SELECT 'Join requests thread', $1, $2, 'personal', id FROM users WHERE login = 'operator' RETURNING id
	`, scopedAgent, scopedSess)
	for _, jr := range []struct {
		agentID int64
		sessID  int64
	}{
		{scopedAgent, scopedSess},
		{legacyAgent, legacyRootSess},
		{legacyAgent, legacyCwdSess},
	} {
		exec(`INSERT INTO entry_requests (thread_id, agent_id, session_id, reason) VALUES ($1, $2, $3, 'need access')`, joinThreadID, jr.agentID, jr.sessID)
	}

	// --- 1. /api/v3/ui/overview window.sessions ---
	overview := get(cookie, "/api/v3/ui/overview")
	windowObj, _ := overview["window"].(map[string]any)
	sessions, _ := windowObj["sessions"].([]any)
	gotOverview := make(map[string]string, len(sessions))
	for _, raw := range sessions {
		s := raw.(map[string]any)
		code, _ := s["code"].(string)
		repo, _ := s["repo"].(string)
		gotOverview[code] = repo
	}
	for code, want := range wantByCode {
		if got := gotOverview[code]; got != want {
			t.Errorf("overview session %s repo = %q, want %q", code, got, want)
		}
	}

	// --- 2. /api/v3/ui/for-you ---
	forYou := get(cookie, "/api/v3/ui/for-you")

	// 2a. context_sessions
	ctxSessions, _ := forYou["context_sessions"].([]any)
	gotCtx := make(map[string]string, len(ctxSessions))
	for _, raw := range ctxSessions {
		s := raw.(map[string]any)
		code, _ := s["code"].(string)
		repo, _ := s["repo"].(string)
		gotCtx[code] = repo
	}
	for code, want := range wantByCode {
		if got := gotCtx[code]; got != want {
			t.Errorf("for-you context_sessions %s repo = %q, want %q", code, got, want)
		}
	}

	// 2b. threads excerpts
	openThreads, _ := forYou["threads"].([]any)
	gotExcerpt := make(map[string]string)
	for _, raw := range openThreads {
		th := raw.(map[string]any)
		excerpts, _ := th["excerpts"].([]any)
		for _, er := range excerpts {
			e := er.(map[string]any)
			code, _ := e["auteur_session_code"].(string)
			repo, _ := e["author_repo"].(string)
			if code != "" {
				gotExcerpt[code] = repo
			}
		}
	}
	for code, want := range wantByCode {
		if got := gotExcerpt[code]; got != want {
			t.Errorf("for-you open_threads excerpt %s author_repo = %q, want %q", code, got, want)
		}
	}

	// 2c. join_requests
	joinReqs, _ := forYou["join_requests"].([]any)
	gotJR := make(map[string]string, len(joinReqs))
	for _, raw := range joinReqs {
		jr := raw.(map[string]any)
		code, _ := jr["session_code"].(string)
		repo, _ := jr["repository"].(string)
		gotJR[code] = repo
	}
	for code, want := range wantByCode {
		if got := gotJR[code]; got != want {
			t.Errorf("for-you join_requests %s repository = %q, want %q", code, got, want)
		}
	}
}
