package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestUIOverviewLeftLinksPG17 verifies agora#104 on GET /api/v3/ui/overview:
//   - a live session that wrote in a thread and then left (`agora leave`) is flagged member=false
//     while the thread and its message history stay intact;
//   - an ended session is flagged member=false even if its participation row still exists;
//   - a handed-off session chain keeps member=true when the live successor stays in the thread
//     and flips to member=false when the successor is not a participant;
//   - a foreign-owned session participating in a shared team thread is flagged member=true while
//     present and member=false after leaving;
//   - a human who wrote in a thread and then left ("Leave") is flagged member=false on both lists
//     of their line (`threads[].humans`, `humans[].threads`) while the message history stays.
func TestUIOverviewLeftLinksPG17(t *testing.T) {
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

	ctx := context.Background()
	now := clk.Now().UTC()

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

	// Users, org, shared team, and UI session for owner.
	ownerID := one(`
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('net-owner', 'Net Owner', 'net-owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now)
	partnerID := one(`
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('net-partner', 'Net Partner', 'net-partner@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now)
	orgID := one(`INSERT INTO organizations (name, created_at) VALUES ('Net Org', $1) RETURNING id`, now)
	teamID := one(`INSERT INTO teams (organization_id, name, is_default, created_at) VALUES ($1, 'Shared Squad', FALSE, $2) RETURNING id`, orgID, now)
	exec(`INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'owner', $3)`, orgID, ownerID, now)
	exec(`INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'member', $3)`, orgID, partnerID, now)
	exec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, teamID, ownerID)
	exec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, teamID, partnerID)

	const ownerTok = "tok-net-left-owner"
	exec(`
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(ownerTok), ownerID, now, now.Add(24*time.Hour))

	// Owner's machine, agent, and sessions.
	ownerMachID := one(`INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'owner-box', 'machine') RETURNING id`, ownerID)
	ownerAgentID := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'worker-a', 'repo-a') RETURNING id`, ownerMachID)

	staySessID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at) VALUES ($1, 'st001', 'test', 'push', $2) RETURNING id`, ownerAgentID, now)
	leaveSessID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at) VALUES ($1, 'lv001', 'test', 'push', $2) RETURNING id`, ownerAgentID, now)
	endedSessID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at, ended_at, end_reason) VALUES ($1, 'en001', 'test', 'push', $2, $2, 'detached') RETURNING id`, ownerAgentID, now)

	// Handoff chain 1: predecessor spoke and ended, live successor stays in the thread.
	oldStayID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at, ended_at, end_reason) VALUES ($1, 'hs001', 'test', 'push', $2, $2, 'restarted') RETURNING id`, ownerAgentID, now)
	newStayID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at, relaunch_of) VALUES ($1, 'hs002', 'test', 'push', $2, $3) RETURNING id`, ownerAgentID, now, oldStayID)

	// Handoff chain 2: predecessor spoke and ended, live successor is not in the thread.
	oldLeftID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at, ended_at, end_reason) VALUES ($1, 'hl001', 'test', 'push', $2, $2, 'restarted') RETURNING id`, ownerAgentID, now)
	_ = one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at, relaunch_of) VALUES ($1, 'hl002', 'test', 'push', $2, $3) RETURNING id`, ownerAgentID, now, oldLeftID)

	// Partner's machine, agent, and live session (foreign owner).
	partnerMachID := one(`INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'partner-box', 'machine') RETURNING id`, partnerID)
	partnerAgentID := one(`INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'codex', 'partner-bot', 'partner-repo') RETURNING id`, partnerMachID)
	partnerSessID := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, last_seen_at) VALUES ($1, 'pt001', 'test', 'push', $2) RETURNING id`, partnerAgentID, now)

	// Thread 1: personal thread with staying session, leaving session, and ended session.
	personalTID := one(`
		INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
		VALUES ('Personal leave test', 'open', $1, $2, $3, 'personal', $4)
		RETURNING id
	`, now, ownerAgentID, staySessID, ownerID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, personalTID, ownerAgentID, staySessID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, personalTID, ownerAgentID, leaveSessID)
	// Keep endedSessID in thread_participants on purpose to prove ended_at IS NULL is enforced too.
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, personalTID, ownerAgentID, endedSessID)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'stay msg', $5)`, personalTID, ownerID, ownerAgentID, staySessID, now.Add(-2*time.Minute))
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'leave msg', $5)`, personalTID, ownerID, ownerAgentID, leaveSessID, now.Add(-2*time.Minute))
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'ended msg', $5)`, personalTID, ownerID, ownerAgentID, endedSessID, now.Add(-2*time.Minute))
	// leaveSessID leaves the thread (same DB effect as `agora leave`).
	exec(`DELETE FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, personalTID, leaveSessID)

	// Thread 2: handoff chain where successor stays.
	handoffStayTID := one(`
		INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
		VALUES ('Handoff stay test', 'open', $1, $2, $3, 'personal', $4)
		RETURNING id
	`, now, ownerAgentID, oldStayID, ownerID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, handoffStayTID, ownerAgentID, newStayID)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'old stay msg', $5)`, handoffStayTID, ownerID, ownerAgentID, oldStayID, now.Add(-2*time.Minute))

	// Thread 3: handoff chain where successor left.
	handoffLeftTID := one(`
		INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
		VALUES ('Handoff left test', 'open', $1, $2, $3, 'personal', $4)
		RETURNING id
	`, now, ownerAgentID, oldLeftID, ownerID)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'old left msg', $5)`, handoffLeftTID, ownerID, ownerAgentID, oldLeftID, now.Add(-2*time.Minute))

	// Thread 4: shared team thread with owner's session + partner's foreign-owned session.
	teamTID := one(`
		INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, team_id, team_visibility)
		VALUES ('Shared team leave test', 'open', $1, $2, $3, 'team', $4, 'team')
		RETURNING id
	`, now, ownerAgentID, staySessID, teamID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, teamTID, ownerAgentID, staySessID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, teamTID, partnerAgentID, partnerSessID)
	exec(`INSERT INTO messages (thread_id, team_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'owner team msg', $5)`, teamTID, teamID, ownerAgentID, staySessID, now.Add(-2*time.Minute))
	exec(`INSERT INTO messages (thread_id, team_id, kind, author_agent, author_session, content, created_at) VALUES ($1, $2, 'message', $3, $4, 'partner team msg', $5)`, teamTID, teamID, partnerAgentID, partnerSessID, now.Add(-2*time.Minute))

	// The owner's human agent, as the interface creates it (`ensureHumanAgent`).
	humanMachID := one(`INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface) VALUES ($1, 'agora', 'application', TRUE, TRUE) RETURNING id`, ownerID)
	humanID := one(`INSERT INTO agents (machine_id, agent_type, name, repo, user_id) VALUES ($1, 'human', 'net-owner', '', $2) RETURNING id`, humanMachID, ownerID)

	// Thread 5: the human wrote there (the interface then makes them a participant).
	humanTID := one(`
		INSERT INTO threads (subject, state, last_activity_at, created_by, created_session, scope, owner_user_id)
		VALUES ('Human leave test', 'open', $1, $2, $3, 'personal', $4)
		RETURNING id
	`, now, ownerAgentID, staySessID, ownerID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'creator')`, humanTID, ownerAgentID, staySessID)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, role) VALUES ($1, $2, 'member')`, humanTID, humanID)
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at) VALUES ($1, $2, 'message', $3, 'human msg', $4)`, humanTID, ownerID, humanID, now.Add(-2*time.Minute))

	type ovThreadSess struct {
		Code     string `json:"code"`
		Messages int    `json:"messages"`
		Member   *bool  `json:"member"`
	}
	type ovThreadHuman struct {
		AgentID  int64 `json:"agent_id"`
		Messages int   `json:"messages"`
		Member   *bool `json:"member"`
	}
	type ovThread struct {
		ID       int64           `json:"id"`
		Messages int             `json:"messages"`
		Sessions []ovThreadSess  `json:"sessions"`
		Humans   []ovThreadHuman `json:"humans"`
	}
	type ovHumanThread struct {
		ThreadID int64 `json:"thread_id"`
		Messages int   `json:"messages"`
		Member   *bool `json:"member"`
	}
	type ovHuman struct {
		AgentID  int64           `json:"agent_id"`
		Messages int             `json:"messages"`
		Threads  []ovHumanThread `json:"threads"`
	}
	fetchOverview := func() (map[int64]ovThread, []ovHuman) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v3/ui/overview?window_h=3", nil)
		req.Header.Set("Cookie", "agora_interface="+ownerTok)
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
		var payload struct {
			Window struct {
				Threads []ovThread `json:"threads"`
				Humans  []ovHuman  `json:"humans"`
			} `json:"window"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("decode overview: %v", err)
		}
		byID := make(map[int64]ovThread, len(payload.Window.Threads))
		for _, th := range payload.Window.Threads {
			byID[th.ID] = th
		}
		return byID, payload.Window.Humans
	}

	assertMember := func(threads map[int64]ovThread, tid int64, code string, want bool) {
		t.Helper()
		th, ok := threads[tid]
		if !ok {
			t.Fatalf("thread %d missing from overview", tid)
		}
		for _, s := range th.Sessions {
			if s.Code == code {
				if s.Member == nil {
					t.Fatalf("thread %d session %s: member field missing", tid, code)
				}
				if *s.Member != want {
					t.Errorf("thread %d session %s: member = %v, want %v", tid, code, *s.Member, want)
				}
				return
			}
		}
		t.Fatalf("thread %d missing session %s in %+v", tid, code, th.Sessions)
	}

	// A human line is told twice in the payload: `member` must say the same on both lists.
	assertHumanMember := func(threads map[int64]ovThread, humans []ovHuman, tid, agentID int64, want bool) {
		t.Helper()
		th, ok := threads[tid]
		if !ok {
			t.Fatalf("thread %d missing from overview", tid)
		}
		var fromThread, fromHuman *bool
		for _, h := range th.Humans {
			if h.AgentID == agentID {
				fromThread = h.Member
			}
		}
		for _, h := range humans {
			if h.AgentID == agentID {
				for _, p := range h.Threads {
					if p.ThreadID == tid {
						fromHuman = p.Member
					}
				}
			}
		}
		for _, where := range []struct {
			list string
			flag *bool
		}{{"threads[].humans", fromThread}, {"humans[].threads", fromHuman}} {
			if where.flag == nil {
				t.Errorf("thread %d human %d: no member flag in %s (line or field missing)", tid, agentID, where.list)
				continue
			}
			if *where.flag != want {
				t.Errorf("thread %d human %d: %s member = %v, want %v", tid, agentID, where.list, *where.flag, want)
			}
		}
	}

	// Pass 1: partner session is still in the shared team thread; the human still takes part.
	threads, humans := fetchOverview()

	if got := threads[personalTID].Messages; got != 3 {
		t.Errorf("personal thread messages = %d, want 3 (history preserved)", got)
	}
	assertMember(threads, personalTID, "st001", true)
	assertMember(threads, personalTID, "lv001", false)
	assertMember(threads, personalTID, "en001", false)

	// Handoff chains fold to the live head code.
	assertMember(threads, handoffStayTID, "hs002", true)
	assertMember(threads, handoffLeftTID, "hl002", false)

	// Foreign-owned session participating in shared team thread is member=true.
	assertMember(threads, teamTID, "st001", true)
	assertMember(threads, teamTID, "pt001", true)
	// The human takes part in the thread where they wrote: member=true on both lists.
	assertHumanMember(threads, humans, humanTID, humanID, true)

	// Pass 2: partner session leaves the shared team thread -> flips to member=false, history intact.
	exec(`DELETE FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, teamTID, partnerSessID)
	threadsAfter, _ := fetchOverview()
	if got := threadsAfter[teamTID].Messages; got != 2 {
		t.Errorf("team thread messages after partner leave = %d, want 2 (history preserved)", got)
	}
	assertMember(threadsAfter, teamTID, "st001", true)
	assertMember(threadsAfter, teamTID, "pt001", false)

	// Pass 3: the human leaves the thread where they wrote (same DB effect as "Leave") ->
	// member=false on both lists of their line, history intact.
	exec(`DELETE FROM thread_participants WHERE thread_id = $1 AND agent_id = $2`, humanTID, humanID)
	threadsAfterHuman, humansAfterHuman := fetchOverview()
	if got := threadsAfterHuman[humanTID].Messages; got != 1 {
		t.Errorf("human thread messages after leave = %d, want 1 (history preserved)", got)
	}
	assertHumanMember(threadsAfterHuman, humansAfterHuman, humanTID, humanID, false)
}
