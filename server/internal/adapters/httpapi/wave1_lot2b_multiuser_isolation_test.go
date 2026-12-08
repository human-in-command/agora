package httpapi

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

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/testpg"
)

func TestWave1Lot2B_MultiUserIsolationPG17(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	now := time.Now().UTC().Truncate(time.Second)
	clk := &mutableTestClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	authSvc.SetEphemeralStore(ephemeral)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-w1-2b")
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-w1-2b")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router := NewRouter(Dependencies{
		Version:       "test-w1-2b",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     ephemeral,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new req %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawBytes, _ := io.ReadAll(resp.Body)
		rawStr := string(rawBytes)
		var out map[string]any
		_ = json.Unmarshal(rawBytes, &out)
		return resp, out, rawStr
	}

	// Seed users: userA, userB, userC share org1/team1; userD is outside the team.
	seedUser := func(login, display string, admin bool) (int64, map[string]string) {
		var uid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, created_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id
		`, login, display, login+"@example.test", admin, now).Scan(&uid); err != nil {
			t.Fatalf("seed user %s: %v", login, err)
		}
		rawTok := "ui-tok-" + login
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
			VALUES ($1, $2, $3, $4)
		`, app.SHA256Hex(rawTok), uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session %s: %v", login, err)
		}
		return uid, map[string]string{
			"Cookie":            "agora_interface=" + rawTok,
			"X-Agora-Interface": "1",
		}
	}

	userAID, uiA := seedUser("user-a", "User Alpha", false)
	userBID, uiB := seedUser("user-b", "User Beta", false)
	userCID, uiC := seedUser("user-c", "User Gamma", false)
	userDID, _ := seedUser("user-d", "User Delta", false)

	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('OrgOne', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	for _, uid := range []int64{userAID, userBID, userCID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at)
			VALUES ($1, $2, 'member', $3)
		`, orgID, uid, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, created_at) VALUES ($1, 'TeamOne', $2) RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	for _, uid := range []int64{userAID, userBID, userCID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3)
		`, teamID, uid, now); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}
	}

	ensureHuman := func(uid int64, login string) int64 {
		a, err := msgRepo.EnsureHumanAgent(ctx, domain.User{ID: uid, Login: login}, now)
		if err != nil {
			t.Fatalf("ensure human %s: %v", login, err)
		}
		return a.ID
	}
	humanAID := ensureHuman(userAID, "user-a")
	humanBID := ensureHuman(userBID, "user-b")
	_ = ensureHuman(userCID, "user-c")

	seedMachineAndAgent := func(ownerID int64, machName, agentName, repo, rawTok string) (int64, int64) {
		var mID, aID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, $2, 'machine', FALSE, FALSE, $3) RETURNING id
		`, ownerID, machName, now).Scan(&mID); err != nil {
			t.Fatalf("seed machine %s: %v", machName, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'bootstrap')
		`, mID, app.SHA256Hex(rawTok), now); err != nil {
			t.Fatalf("seed machine token %s: %v", machName, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'claude', $2, $3, $4, $4) RETURNING id
		`, mID, agentName, repo, now).Scan(&aID); err != nil {
			t.Fatalf("seed agent %s: %v", agentName, err)
		}
		return mID, aID
	}
	seedSession := func(agentID int64, code, role, rawTok string) (int64, map[string]string) {
		var sID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
			VALUES ($1, $2, $3, 'cli', 'push', $4, $4) RETURNING id
		`, agentID, code, role, now).Scan(&sID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return sID, map[string]string{
			"X-Agora-Token":   rawTok,
			"X-Agora-Session": code,
		}
	}

	_, agentAID := seedMachineAndAgent(userAID, "alpha-secret-box", "worker-a", "alpha-secret-repo", "tok-a")
	sessALiaisonID, hdrALiaison := seedSession(agentAID, "al001", "Liaison TeamOne", "tok-a")
	sessAWorkID, hdrAWork := seedSession(agentAID, "aw002", "Work Session", "tok-a")

	_, agentBID := seedMachineAndAgent(userBID, "beta-secret-box", "worker-b", "beta-secret-repo", "tok-b")
	sessBLiaisonID, hdrBLiaison := seedSession(agentBID, "bl001", "Liaison TeamOne", "tok-b")

	_, agentCID := seedMachineAndAgent(userCID, "gamma-secret-box", "worker-c", "gamma-secret-repo", "tok-c")
	sessCLiaisonID, hdrCLiaison := seedSession(agentCID, "cl001", "Liaison TeamOne", "tok-c")
	sessCWorkID, _ := seedSession(agentCID, "cw002", "Work Session", "tok-c")

	// Seed active availabilities for agentA (liaison = sessALiaisonID, direction = 'both'),
	// agentB (liaison = sessBLiaisonID, direction = 'both'),
	// agentC (liaison = sessCLiaisonID, direction = 'both').
	var availAID, availBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5) RETURNING id
	`, agentAID, teamID, userAID, now, sessALiaisonID).Scan(&availAID); err != nil {
		t.Fatalf("seed avail A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5) RETURNING id
	`, agentBID, teamID, userBID, now, sessBLiaisonID).Scan(&availBID); err != nil {
		t.Fatalf("seed avail B: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5)
	`, agentCID, teamID, userCID, now, sessCLiaisonID); err != nil {
		t.Fatalf("seed avail C: %v", err)
	}

	// =========================================================================
	// 1. Private Team Threads (team_visibility='participants') + ListThreads + Rule 12
	// =========================================================================
	t.Run("1_PrivateTeamThreads_ListThreads_Rule12", func(t *testing.T) {
		// Create a personal thread owned by userA.
		var personalTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, owner_user_id, created_by, state, created_at, last_activity_at)
			VALUES ('Alpha Personal Secret', 'personal', $1, $2, 'open', $3, $3) RETURNING id
		`, userAID, humanAID, now).Scan(&personalTID); err != nil {
			t.Fatalf("seed personal thread: %v", err)
		}

		// Create a hidden team thread (team_visibility='participants') with userA's liaison + userB's human row.
		// Note: userA's human row is NOT a participant, so userA only sees it via Rule 12!
		var hiddenTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, team_id, team_visibility, created_by, state, created_at, last_activity_at)
			VALUES ('Hidden 1-to-1 Team Thread', 'team', $1, 'participants', $2, 'open', $3, $3) RETURNING id
		`, teamID, agentAID, now).Scan(&hiddenTID); err != nil {
			t.Fatalf("seed hidden team thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0),
			       ($1, $5, NULL, 'member', $4, 0)
		`, hiddenTID, agentAID, sessALiaisonID, now, humanBID); err != nil {
			t.Fatalf("seed hidden participants: %v", err)
		}
		// Seed a message and a deck in the hidden thread.
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, team_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, 'Confidential 1-to-1 content', $5)
		`, hiddenTID, teamID, agentAID, sessALiaisonID, now); err != nil {
			t.Fatalf("seed hidden msg: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO decks (thread_id, title, nature, audience, state, owner_agent, created_session, created_at)
			VALUES ($1, 'Hidden Deck Secret', 'read', 'human', 'ready', $2, $3, $4)
		`, hiddenTID, agentAID, sessALiaisonID, now); err != nil {
			t.Fatalf("seed hidden deck: %v", err)
		}

		// Non-participating team member (userC) MUST get 404 on thread detail, messages, post, and open-to-team.
		for _, tc := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", hiddenTID), nil},
			{http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", hiddenTID), nil},
			{http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", hiddenTID), map[string]any{"content": "snooping"}},
			{http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/open-to-team", hiddenTID), map[string]any{"confirm": true}},
		} {
			resp, _, raw := doJSON(tc.method, tc.path, tc.body, uiC)
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("non-participant userC %s %s: status=%d, want 404 (body=%s)", tc.method, tc.path, resp.StatusCode, raw)
			}
		}

		// Non-participating team liaison (sessCLiaisonID) MUST also get 404 on hidden team thread.
		resp, _, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", hiddenTID), nil, hdrCLiaison)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("non-participating liaison C GET hidden thread: status=%d, want 404 (body=%s)", resp.StatusCode, raw)
		}

		// Non-participating team member (userC) MUST NOT see hidden thread or userA's personal thread in ListThreads, ForYou, Documents, Overview, or Recent.
		for _, ep := range []string{
			"/api/v3/threads",
			"/api/v3/ui/for-you",
			"/api/v3/ui/documents",
			"/api/v3/ui/overview?window_h=3",
			"/api/v3/ui/recent?since_s=60",
		} {
			r2, _, bodyStr := doJSON(http.MethodGet, ep, nil, uiC)
			if r2.StatusCode != http.StatusOK {
				t.Fatalf("userC GET %s: status=%d body=%s", ep, r2.StatusCode, bodyStr)
			}
			if strings.Contains(bodyStr, "Hidden 1-to-1 Team Thread") || strings.Contains(bodyStr, "Hidden Deck Secret") || strings.Contains(bodyStr, "Alpha Personal Secret") {
				t.Fatalf("SECURITY LEAK: userC GET %s leaked hidden/personal thread: %s", ep, bodyStr)
			}
		}

		// Human participant (userB) MUST see the hidden thread, and MUST NOT see userA's personal thread.
		rB, _, bodyB := doJSON(http.MethodGet, "/api/v3/threads", nil, uiB)
		if rB.StatusCode != http.StatusOK || !strings.Contains(bodyB, "Hidden 1-to-1 Team Thread") {
			t.Fatalf("participant userB should see hidden thread in ListThreads: status=%d body=%s", rB.StatusCode, bodyB)
		}
		if strings.Contains(bodyB, "Alpha Personal Secret") {
			t.Fatalf("SECURITY LEAK: non-admin userB saw userA personal thread: %s", bodyB)
		}

		// Rule 12: userA (owner of admitted liaison sessALiaisonID, NOT a human participant) MUST see hidden thread in ListThreads, Detail, ForYou, Documents.
		rA, _, bodyA := doJSON(http.MethodGet, "/api/v3/threads", nil, uiA)
		if rA.StatusCode != http.StatusOK || !strings.Contains(bodyA, "Hidden 1-to-1 Team Thread") {
			t.Fatalf("Rule 12: owner userA should see hidden thread via admitted liaison: status=%d body=%s", rA.StatusCode, bodyA)
		}
		rADet, detA, rawADet := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", hiddenTID), nil, uiA)
		if rADet.StatusCode != http.StatusOK {
			t.Fatalf("Rule 12: owner userA GET hidden thread detail: status=%d body=%s", rADet.StatusCode, rawADet)
		}
		if detA["visible_to"] == nil {
			t.Fatalf("expected visible_to to be populated on hidden team thread detail: %s", rawADet)
		}
		rADocs, _, bodyADocs := doJSON(http.MethodGet, "/api/v3/ui/documents", nil, uiA)
		if rADocs.StatusCode != http.StatusOK || !strings.Contains(bodyADocs, "Hidden Deck Secret") {
			t.Fatalf("Rule 12: owner userA should see hidden deck in /ui/documents: status=%d body=%s", rADocs.StatusCode, bodyADocs)
		}

		// Rule 12 strictness: force-insert userC's WORK session (NOT a liaison!) into thread_participants.
		// userC MUST STILL NOT see the hidden thread (forced/unadmitted participation opens nothing!).
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, hiddenTID, agentCID, sessCWorkID, now); err != nil {
			t.Fatalf("force-insert work session participant: %v", err)
		}
		rCForced, _, rawCForced := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", hiddenTID), nil, uiC)
		if rCForced.StatusCode != http.StatusNotFound {
			t.Fatalf("Rule 12 strictness: forced work session MUST NOT grant userC access: status=%d body=%s", rCForced.StatusCode, rawCForced)
		}
		rCList, _, rawCList := doJSON(http.MethodGet, "/api/v3/threads", nil, uiC)
		if rCList.StatusCode != http.StatusOK || strings.Contains(rawCList, "Hidden 1-to-1 Team Thread") {
			t.Fatalf("Rule 12 strictness: forced work session MUST NOT leak hidden thread in ListThreads: %s", rawCList)
		}
	})

	// =========================================================================
	// 2. Liaison Isolation & dispo:<n> Addresses
	// =========================================================================
	t.Run("2_LiaisonIsolation_And_DispoAddresses", func(t *testing.T) {
		// Set agentA availability to direction='listen' only.
		if _, err := pool.Exec(ctx, `UPDATE availabilities SET direction = 'listen' WHERE id = $1`, availAID); err != nil {
			t.Fatalf("set listen direction: %v", err)
		}

		// Work session of agentA MUST NOT open a team thread.
		resp, _, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Work Session Attempt",
			"team_id":      teamID,
			"participants": []string{"user-b@agora"},
		}, hdrAWork)
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("work session opening team thread: status=%d, want 404/403 (body=%s)", resp.StatusCode, raw)
		}

		// Liaison session with direction='listen' MUST NOT open a team thread.
		resp, _, raw = doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Listen-Only Liaison Attempt",
			"team_id":      teamID,
			"participants": []string{"user-b@agora"},
		}, hdrALiaison)
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("listen-only liaison opening team thread: status=%d, want 404/403 (body=%s)", resp.StatusCode, raw)
		}

		// Set agentA availability to direction='open' only.
		if _, err := pool.Exec(ctx, `UPDATE availabilities SET direction = 'open' WHERE id = $1`, availAID); err != nil {
			t.Fatalf("set open direction: %v", err)
		}

		// Liaison session with direction='open' CAN open a team thread and target agentB via dispo:<availBID>!
		resp, createdBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Liaison Open With Dispo",
			"team_id":      teamID,
			"participants": []string{fmt.Sprintf("dispo:%d", availBID)},
		}, hdrALiaison)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("open-direction liaison creating team thread with dispo:<n>: status=%d, want 201 (body=%s)", resp.StatusCode, raw)
		}
		teamTID := int64(createdBody["id"].(float64))

		// Verify agentB joined specifically at its liaison session (sessBLiaisonID), not whole-agent.
		var joinedSessID *int64
		if err := pool.QueryRow(ctx, `
			SELECT session_id FROM thread_participants WHERE thread_id = $1 AND agent_id = $2
		`, teamTID, agentBID).Scan(&joinedSessID); err != nil || joinedSessID == nil || *joinedSessID != sessBLiaisonID {
			t.Fatalf("expected agentB to join with liaison session %d, got %v (err=%v)", sessBLiaisonID, joinedSessID, err)
		}

		// Because agentA is direction='open' only, userB CANNOT invite dispo:<availAID> into another team thread.
		rOpenOnly, _, rawOpenOnly := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Invite Open-Only Agent",
			"team_id":      teamID,
			"participants": []string{fmt.Sprintf("dispo:%d", availAID)},
		}, uiB)
		if rOpenOnly.StatusCode != http.StatusNotFound {
			t.Fatalf("inviting open-only availability via dispo:<n>: status=%d, want 404 (body=%s)", rOpenOnly.StatusCode, rawOpenOnly)
		}

		// Work session of agentA CANNOT read or post in teamTID even if force-inserted into thread_participants.
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, teamTID, agentAID, sessAWorkID, now); err != nil {
			t.Fatalf("force-insert work session: %v", err)
		}
		rWorkRead, _, rawWorkRead := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", teamTID), nil, hdrAWork)
		if rWorkRead.StatusCode != http.StatusNotFound {
			t.Fatalf("work session reading team thread: status=%d, want 404 (body=%s)", rWorkRead.StatusCode, rawWorkRead)
		}

		// Restore direction='both' for agentA, then verify expired availability is rejected.
		if _, err := pool.Exec(ctx, `
			UPDATE availabilities SET direction = 'both', expires_at = $2 WHERE id = $1
		`, availAID, now.Add(-1*time.Minute)); err != nil {
			t.Fatalf("expire availability: %v", err)
		}
		rExp, _, rawExp := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", teamTID), nil, hdrALiaison)
		if rExp.StatusCode != http.StatusNotFound {
			t.Fatalf("expired liaison reading team thread: status=%d, want 404 (body=%s)", rExp.StatusCode, rawExp)
		}

		// Clear expiry and restore active availability for subsequent subtests.
		if _, err := pool.Exec(ctx, `UPDATE availabilities SET expires_at = NULL WHERE id = $1`, availAID); err != nil {
			t.Fatalf("restore availability: %v", err)
		}
	})

	// =========================================================================
	// 3. Cross-Owner Metadata Masking & message.external Anti-Injection Marker
	// =========================================================================
	t.Run("3_CrossOwnerMasking_And_ExternalMarker", func(t *testing.T) {
		// Create an open team thread between agentA liaison, agentB liaison, and userA human.
		resp, body, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Cross-Owner Masking Thread",
			"team_id":      teamID,
			"participants": []string{fmt.Sprintf("dispo:%d", availBID), "user-a@agora"},
		}, hdrALiaison)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create masking thread: status=%d body=%s", resp.StatusCode, raw)
		}
		sharedTID := int64(body["id"].(float64))

		// Seed session model and metrics on agentA's liaison session to verify metrics are masked for userB.
		if _, err := pool.Exec(ctx, `UPDATE sessions SET model = 'claude-secret-model' WHERE id = $1`, sessALiaisonID); err != nil {
			t.Fatalf("seed session model: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO session_metrics (session_id, context_used, context_max, measured_at)
			VALUES ($1, 12000, 200000, $2)
			ON CONFLICT (session_id) DO UPDATE SET context_used = EXCLUDED.context_used
		`, sessALiaisonID, now); err != nil {
			t.Fatalf("seed session_metrics: %v", err)
		}

		// Post messages from agentA liaison, userA human, and agentB liaison.
		rMA, mABody, rawMA := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
			"content": "Message from Alpha liaison",
		}, hdrALiaison)
		if rMA.StatusCode != http.StatusCreated {
			t.Fatalf("post msg from A liaison: status=%d body=%s", rMA.StatusCode, rawMA)
		}
		msgAID := int64(mABody["message"].(map[string]any)["id"].(float64))

		rMH, mHBody, rawMH := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
			"content": "Message from Alpha human",
		}, uiA)
		if rMH.StatusCode != http.StatusCreated {
			t.Fatalf("post msg from A human: status=%d body=%s", rMH.StatusCode, rawMH)
		}
		msgHumanAID := int64(mHBody["message"].(map[string]any)["id"].(float64))

		// Catch Beta liaison up before posting (blind-write guard).
		doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), nil, hdrBLiaison)

		rMB, mBBody, rawMB := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
			"content": "Message from Beta liaison",
		}, hdrBLiaison)
		if rMB.StatusCode != http.StatusCreated {
			t.Fatalf("post msg from B liaison: status=%d body=%s", rMB.StatusCode, rawMB)
		}
		msgBID := int64(mBBody["message"].(map[string]any)["id"].(float64))

		// Seed a gateway guest message on sharedTID.
		var guestMachID, guestAgentID, guestMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, 'gateway', 'application', FALSE, FALSE, $2)
			ON CONFLICT (owner_user_id, name) DO UPDATE SET name = EXCLUDED.name
			RETURNING id
		`, userAID, now).Scan(&guestMachID); err != nil {
			t.Fatalf("seed gateway machine: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'guest', 'external-guest', 'aucun', $2, $2) RETURNING id
		`, guestMachID, now).Scan(&guestAgentID); err != nil {
			t.Fatalf("seed guest agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, team_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'Message from external guest', $4) RETURNING id
		`, sharedTID, teamID, guestAgentID, now).Scan(&guestMsgID); err != nil {
			t.Fatalf("seed guest msg: %v", err)
		}

		// Seed delivery receipts for both sessALiaisonID and sessBLiaisonID.
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			VALUES ($1, $3, $4, $5, 'push'), ($2, $3, $4, $5, 'push')
			ON CONFLICT (session_id, thread_id) DO UPDATE SET received_upto = EXCLUDED.received_upto, received_at = EXCLUDED.received_at
		`, sessALiaisonID, sessBLiaisonID, sharedTID, msgBID, now); err != nil {
			t.Fatalf("seed thread_receipts: %v", err)
		}

		// 3a. Thread detail as userB: masks alpha-secret-box, alpha-secret-repo, metrics, model.
		rDet, detBody, detRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", sharedTID), nil, uiB)
		if rDet.StatusCode != http.StatusOK {
			t.Fatalf("userB GET thread detail: status=%d body=%s", rDet.StatusCode, detRaw)
		}
		for _, forbidden := range []string{"alpha-secret-box", "alpha-secret-repo", "claude-secret-model", "worker-a"} {
			if strings.Contains(detRaw, forbidden) {
				t.Fatalf("SECURITY LEAK: thread detail for userB leaked %q: %s", forbidden, detRaw)
			}
		}
		parts := detBody["participants"].([]any)
		var sawExternalA bool
		for _, rawP := range parts {
			p := rawP.(map[string]any)
			if p["external"] == true && p["agent_type"] != "human" {
				sawExternalA = true
				if p["handle"] != nil || p["machine"] != nil || p["repo"] != nil || p["metrics"] != nil {
					t.Fatalf("expected foreign agent metadata masked for userB, got: %v", p)
				}
				if p["name"] == "worker-a" || p["public_name_source"] == nil {
					t.Fatalf("expected foreign agent public name for userB, got: %v", p)
				}
			}
		}
		if !sawExternalA {
			t.Fatalf("expected masked external participant for userB, got: %v", parts)
		}

		// 3b. /threads?view=owner as agentB liaison: masks alpha-secret-box, alpha-secret-repo, al001.
		rOwn, _, ownRaw := doJSON(http.MethodGet, "/api/v3/threads?view=owner", nil, hdrBLiaison)
		if rOwn.StatusCode != http.StatusOK {
			t.Fatalf("agentB GET /threads?view=owner: status=%d body=%s", rOwn.StatusCode, ownRaw)
		}
		for _, forbidden := range []string{"alpha-secret-box", "alpha-secret-repo", "al001"} {
			if strings.Contains(ownRaw, forbidden) {
				t.Fatalf("SECURITY LEAK: /threads?view=owner leaked %q: %s", forbidden, ownRaw)
			}
		}

		// 3c. Messages read by agentB liaison: anti-injection message.external marker on foreign agent, foreign human, and guest; absent on own agent.
		rMsgs, msgsBody, msgsRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), nil, hdrBLiaison)
		if rMsgs.StatusCode != http.StatusOK {
			t.Fatalf("agentB GET messages: status=%d body=%s", rMsgs.StatusCode, msgsRaw)
		}
		if strings.Contains(msgsRaw, "alpha-secret-box") || strings.Contains(msgsRaw, "alpha-secret-repo") || strings.Contains(msgsRaw, "al001") {
			t.Fatalf("SECURITY LEAK: GET messages leaked foreign metadata to agentB: %s", msgsRaw)
		}
		items := msgsBody["items"].([]any)
		checked := map[int64]bool{}
		for _, rawIt := range items {
			it := rawIt.(map[string]any)
			mid := int64(it["id"].(float64))
			checked[mid] = true
			switch mid {
			case msgAID, msgHumanAID, guestMsgID:
				ext, ok := it["external"].(map[string]any)
				if !ok || ext["name"] == nil || ext["name"] == "" {
					t.Fatalf("expected message %d to carry external anti-injection marker for agentB, got: %v", mid, it["external"])
				}
			case msgBID:
				if it["external"] != nil {
					t.Fatalf("own message %d must NOT carry external marker, got: %v", mid, it["external"])
				}
			}
		}
		for _, wantID := range []int64{msgAID, msgHumanAID, msgBID, guestMsgID} {
			if !checked[wantID] {
				t.Fatalf("message %d missing from GET messages response", wantID)
			}
		}

		// 3d. /ui/recent as userB: masks foreign author handle & session_code, and filters deliveries to userB's sessions only.
		rRec, recBody, recRaw := doJSON(http.MethodGet, "/api/v3/ui/recent?since_s=60", nil, uiB)
		if rRec.StatusCode != http.StatusOK {
			t.Fatalf("userB GET /ui/recent: status=%d body=%s", rRec.StatusCode, recRaw)
		}
		if strings.Contains(recRaw, "alpha-secret-box") || strings.Contains(recRaw, "al001") {
			t.Fatalf("SECURITY LEAK: /ui/recent leaked foreign machine or session_code: %s", recRaw)
		}
		delivs, _ := recBody["deliveries"].([]any)
		for _, rawD := range delivs {
			d := rawD.(map[string]any)
			if d["session_code"] == "al001" {
				t.Fatalf("SECURITY LEAK: /ui/recent leaked foreign delivery receipt al001: %v", d)
			}
		}

		// 3e. /ui/overview last3 as userB: masks foreign author_code (al001).
		rOv, ovBody, ovRaw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, uiB)
		if rOv.StatusCode != http.StatusOK {
			t.Fatalf("userB GET /ui/overview: status=%d body=%s", rOv.StatusCode, ovRaw)
		}
		win := ovBody["window"].(map[string]any)
		for _, rawTh := range win["threads"].([]any) {
			th := rawTh.(map[string]any)
			if int64(th["id"].(float64)) == sharedTID {
				for _, rawL := range th["last3"].([]any) {
					l := rawL.(map[string]any)
					if l["author_code"] == "al001" {
						t.Fatalf("SECURITY LEAK: overview last3 leaked foreign session_code al001: %v", l)
					}
				}
			}
		}
	})

	// =========================================================================
	// 4. ProjectsRepo.SessionHasExternalThread
	// =========================================================================
	t.Run("4_SessionHasExternalThread", func(t *testing.T) {
		_, testAgentID := seedMachineAndAgent(userDID, "delta-box", "worker-d", "delta-repo", "tok-d")
		testSessID, _ := seedSession(testAgentID, "dd001", "Work", "tok-d")

		// No threads -> false.
		hasExt, err := projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || hasExt {
			t.Fatalf("empty session: got hasExt=%v err=%v, want false", hasExt, err)
		}

		// 4a. Open personal thread owned by userD with only own agent -> false.
		var ownPersonalTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, owner_user_id, created_by, state, created_at, last_activity_at)
			VALUES ('Delta Own Personal', 'personal', $1, $2, 'open', $3, $3) RETURNING id
		`, userDID, testAgentID, now).Scan(&ownPersonalTID); err != nil {
			t.Fatalf("seed own personal thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0)
		`, ownPersonalTID, testAgentID, testSessID, now); err != nil {
			t.Fatalf("add own participant: %v", err)
		}
		hasExt, err = projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || hasExt {
			t.Fatalf("own personal thread only: got hasExt=%v err=%v, want false", hasExt, err)
		}

		// 4b. Archived team thread MUST NOT count as external (t.archived_at IS NULL required).
		var archivedTeamTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, team_id, created_by, state, archived_at, created_at, last_activity_at)
			VALUES ('Archived Team Thread', 'team', $1, $2, 'open', $3, $3, $3) RETURNING id
		`, teamID, testAgentID, now).Scan(&archivedTeamTID); err != nil {
			t.Fatalf("seed archived team thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, archivedTeamTID, testAgentID, testSessID, now); err != nil {
			t.Fatalf("add archived team participant: %v", err)
		}
		hasExt, err = projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || hasExt {
			t.Fatalf("archived team thread must not count: got hasExt=%v err=%v, want false", hasExt, err)
		}

		// 4c. Foreign owner_user_id on an open personal thread -> true.
		var foreignOwnerTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, owner_user_id, created_by, state, created_at, last_activity_at)
			VALUES ('Foreign Owner Personal', 'personal', $1, $2, 'open', $3, $3) RETURNING id
		`, userAID, testAgentID, now).Scan(&foreignOwnerTID); err != nil {
			t.Fatalf("seed foreign owner thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, foreignOwnerTID, testAgentID, testSessID, now); err != nil {
			t.Fatalf("add foreign owner participant: %v", err)
		}
		hasExt, err = projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || !hasExt {
			t.Fatalf("foreign owner_user_id thread: got hasExt=%v err=%v, want true", hasExt, err)
		}
		// Close it so subsequent checks isolate each condition.
		_, _ = pool.Exec(ctx, `UPDATE threads SET state = 'closed' WHERE id = $1`, foreignOwnerTID)

		// 4d. Guest participant (agent_type='guest') in own personal thread -> true.
		var guestMachD, guestAgentD int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, 'gateway', 'application', FALSE, FALSE, $2) RETURNING id
		`, userDID, now).Scan(&guestMachD); err != nil {
			t.Fatalf("seed guest machine D: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'guest', 'guest-d', 'aucun', $2, $2) RETURNING id
		`, guestMachD, now).Scan(&guestAgentD); err != nil {
			t.Fatalf("seed guest agent D: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, NULL, 'member', $3, 0)
		`, ownPersonalTID, guestAgentD, now); err != nil {
			t.Fatalf("add guest participant: %v", err)
		}
		hasExt, err = projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || !hasExt {
			t.Fatalf("guest participant in personal thread: got hasExt=%v err=%v, want true", hasExt, err)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM thread_participants WHERE thread_id = $1 AND agent_id = $2`, ownPersonalTID, guestAgentD)

		// 4e. Foreign human participant (a2.user_id <> ownerUserID) -> true.
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, NULL, 'member', $3, 0)
		`, ownPersonalTID, humanBID, now); err != nil {
			t.Fatalf("add foreign human participant: %v", err)
		}
		hasExt, err = projRepo.SessionHasExternalThread(ctx, testAgentID, testSessID, userDID, now)
		if err != nil || !hasExt {
			t.Fatalf("foreign human participant: got hasExt=%v err=%v, want true", hasExt, err)
		}
	})
}
