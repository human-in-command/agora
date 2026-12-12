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

// TestForYouThreadsScopeAndParticipationPG17 verifies that GET /api/v3/ui/for-you tells,
// for each thread it lists, its scope and whether the caller takes part in it
// (`me_participant`), under the rule of the thread list. The interface can then file a
// personal thread between agents apart from the caller's own threads, as the thread column
// does. Team threads stay listed.
func TestForYouThreadsScopeAndParticipationPG17(t *testing.T) {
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

	setupBody := strings.NewReader(`{"login":"operator","email":"operator@example.com","display_name":"Operator","organization_name":"Org","personal_code":"participation-test-code-2026"}`)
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

	// The caller, their human agent, and two machine agents with a session each.
	var userID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&userID); err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	machID := one(`INSERT INTO machines (name, kind, owner_user_id) VALUES ('worker-box', 'machine', $1) RETURNING id`, userID)
	humanID := one(`INSERT INTO agents (name, machine_id, agent_type, repo, user_id) VALUES ('operator', $1, 'human', 'aucun', $2) RETURNING id`, machID, userID)
	agentA := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('alpha', $1, 'codex', 'repo-a') RETURNING id`, machID)
	agentB := one(`INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ('beta', $1, 'gemini', 'repo-b') RETURNING id`, machID)
	sessA := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'alp01', 'codex', 'push') RETURNING id`, agentA)
	sessB := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode) VALUES ($1, 'bet01', 'gemini', 'push') RETURNING id`, agentB)

	// Another user and their human agent: their participation never makes a thread mine.
	otherID := one(`INSERT INTO users (login, display_name, email, platform_admin, state, created_at) VALUES ('other-op', 'Other Operator', 'other-op@example.test', FALSE, 'active', now()) RETURNING id`)
	otherMachID := one(`INSERT INTO machines (name, kind, owner_user_id) VALUES ('other-box', 'machine', $1) RETURNING id`, otherID)
	otherHumanID := one(`INSERT INTO agents (name, machine_id, agent_type, repo, user_id) VALUES ('other-op', $1, 'human', 'aucun', $2) RETURNING id`, otherMachID, otherID)

	// A team the caller belongs to: its threads are visible to them, joined or not.
	orgID := one(`INSERT INTO organizations (name, created_at) VALUES ('Participation Org', now()) RETURNING id`)
	teamID := one(`INSERT INTO teams (organization_id, name, is_default, created_at) VALUES ($1, 'Core Team', TRUE, now()) RETURNING id`, orgID)
	exec(`INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, now())`, teamID, userID)

	personal := func(subject string) int64 {
		return one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id) VALUES ($1, $2, 'open', 'personal', $3) RETURNING id`, subject, humanID, userID)
	}
	team := func(subject string) int64 {
		return one(`INSERT INTO threads (subject, created_by, state, scope, team_id, team_visibility) VALUES ($1, $2, 'open', 'team', $3, 'team') RETURNING id`, subject, agentA, teamID)
	}
	addPart := func(tid, aid int64, sid *int64, role string) {
		exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, $4)`, tid, aid, sid, role)
	}

	thMine := personal("Thread the caller takes part in")
	addPart(thMine, agentA, &sessA, "creator")
	addPart(thMine, humanID, nil, "member")

	thAgentsOnly := personal("Thread between agents only")
	addPart(thAgentsOnly, agentA, &sessA, "creator")
	addPart(thAgentsOnly, agentB, &sessB, "member")

	thOtherHuman := personal("Thread another human takes part in")
	addPart(thOtherHuman, agentA, &sessA, "creator")
	addPart(thOtherHuman, otherHumanID, nil, "member")

	// The thread list ignores a participant row bound to an ended session: so does For You.
	thEndedRow := personal("Thread whose caller row belongs to an ended session")
	addPart(thEndedRow, agentA, &sessA, "creator")
	endedSess := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, ended_at, end_reason) VALUES ($1, 'hmn01', 'test', 'push', now(), 'expired') RETURNING id`, humanID)
	addPart(thEndedRow, humanID, &endedSess, "member")

	thTeamToJoin := team("Team thread the caller has not joined")
	addPart(thTeamToJoin, agentA, &sessA, "creator")

	thTeamMine := team("Team thread the caller takes part in")
	addPart(thTeamMine, agentA, &sessA, "creator")
	addPart(thTeamMine, humanID, nil, "member")

	cases := []struct {
		name          string
		threadID      int64
		scope         string
		meParticipant bool
	}{
		{"personal thread the caller takes part in", thMine, "personal", true},
		{"team thread the caller takes part in", thTeamMine, "team", true},
		{"personal thread between agents only", thAgentsOnly, "personal", false},
		{"personal thread another human takes part in", thOtherHuman, "personal", false},
		{"caller's participant row bound to an ended session", thEndedRow, "personal", false},
		{"team thread the caller has not joined", thTeamToJoin, "team", false},
	}

	// The threads of a payload, by id: `thread_id` for For You, `id` for the list.
	threadID := func(m map[string]any) int64 {
		if id, ok := m["thread_id"].(float64); ok {
			return int64(id)
		}
		id, _ := m["id"].(float64)
		return int64(id)
	}
	byID := func(items []any) map[int64]map[string]any {
		out := make(map[int64]map[string]any, len(items))
		for _, it := range items {
			m, _ := it.(map[string]any)
			out[threadID(m)] = m
		}
		return out
	}
	forYouRaw, _ := get(cookie, "/api/v3/ui/for-you")["threads"].([]any)
	listRaw, _ := get(cookie, "/api/v3/threads?state=open")["items"].([]any)
	forYouThreads, listThreads := byID(forYouRaw), byID(listRaw)
	if len(forYouThreads) != len(cases) {
		t.Fatalf("For You lists %d threads (%v), want the %d seeded ones", len(forYouThreads), forYouRaw, len(cases))
	}
	if len(listThreads) != len(cases) {
		t.Fatalf("the thread list returns %d threads (%v), want the %d seeded ones", len(listThreads), listRaw, len(cases))
	}

	for _, c := range cases {
		fy := forYouThreads[c.threadID]
		if got, _ := fy["scope"].(string); got != c.scope {
			t.Errorf("%s: For You scope = %q, want %q", c.name, fy["scope"], c.scope)
		}
		if got, _ := fy["me_participant"].(bool); got != c.meParticipant {
			t.Errorf("%s: For You me_participant = %v, want %v", c.name, fy["me_participant"], c.meParticipant)
		}
		// The thread column and For You file a thread alike: same answer from both.
		lt := listThreads[c.threadID]
		if lt["scope"] != fy["scope"] || lt["me_participant"] != fy["me_participant"] {
			t.Errorf("%s: the thread list says scope=%v me_participant=%v, For You says scope=%v me_participant=%v",
				c.name, lt["scope"], lt["me_participant"], fy["scope"], fy["me_participant"])
		}
	}
}
