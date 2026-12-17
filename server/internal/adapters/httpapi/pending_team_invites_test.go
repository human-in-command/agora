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

func TestPendingTeamInvitesAndThreadGrantsIntegration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &o2SpyEventBus{}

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
		t.Fatalf("secret key ring: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		EventBus:      bus,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
		PasskeyRPID:   "localhost",
		PasskeyOrigin: "https://localhost",
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		_ = json.Unmarshal(rawResp, &parsed)
		return resp, parsed, string(rawResp)
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// Seed 3 users:
	// - ownerUser: member of teamAlpha, owns private agents (agent-one, agent-two, agent-three).
	// - teammateUser: member of teamAlpha AND teamBeta.
	// - outsiderUser: NOT a member of teamAlpha; member of teamBeta with agent-outsider lent to teamBeta.
	var ownerID, teammateID, outsiderID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('owner-u', 'Owner Operator', 'owner@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('teammate-u', 'Teammate Operator', 'teammate@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&teammateID); err != nil {
		t.Fatalf("seed teammate user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('outsider-u', 'Outsider Operator', 'outsider@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&outsiderID); err != nil {
		t.Fatalf("seed outsider user: %v", err)
	}

	ownerTok := "pti-owner-ui-tok"
	teammateTok := "pti-teammate-ui-tok"
	for _, pair := range []struct {
		uid int64
		tok string
	}{
		{ownerID, ownerTok},
		{teammateID, teammateTok},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(pair.tok), pair.uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session: %v", err)
		}
	}
	ownerHeaders := map[string]string{
		"Cookie":            "odea_interface=" + ownerTok,
		"X-Agora-Interface": "1",
	}
	teammateHeaders := map[string]string{
		"Cookie":            "odea_interface=" + teammateTok,
		"X-Agora-Interface": "1",
	}

	// Seed org, teamAlpha (owner + teammate), and teamBeta (teammate + outsider).
	var orgID, teamAlphaID, teamBetaID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Test Org', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	for _, uid := range []int64{ownerID, teammateID, outsiderID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at)
			VALUES ($1, $2, 'member', $3)
		`, orgID, uid, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Alpha Squad', FALSE, $2) RETURNING id
	`, orgID, now).Scan(&teamAlphaID); err != nil {
		t.Fatalf("seed teamAlpha: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Beta Squad', FALSE, $2) RETURNING id
	`, orgID, now).Scan(&teamBetaID); err != nil {
		t.Fatalf("seed teamBeta: %v", err)
	}
	for _, pair := range []struct {
		tid, uid int64
	}{
		{teamAlphaID, ownerID},
		{teamAlphaID, teammateID},
		{teamBetaID, teammateID},
		{teamBetaID, outsiderID},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
		`, pair.tid, pair.uid); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}
	}

	// Seed owner's private machine + 3 private agents (no availability yet).
	var ownerMachID, outsiderMachID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'owner-private-box', 'machine', FALSE, FALSE, $2)
		RETURNING id
	`, ownerID, now).Scan(&ownerMachID); err != nil {
		t.Fatalf("seed owner machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, ownerMachID, app.SHA256Hex("owner-mach-tok"), now); err != nil {
		t.Fatalf("seed owner machine token: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'outsider-box', 'machine', FALSE, FALSE, $2)
		RETURNING id
	`, outsiderID, now).Scan(&outsiderMachID); err != nil {
		t.Fatalf("seed outsider machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, outsiderMachID, app.SHA256Hex("outsider-mach-tok"), now); err != nil {
		t.Fatalf("seed outsider machine token: %v", err)
	}

	seedAgent := func(machID int64, name string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'claude', $2, 'private-repo', $3, $3)
			RETURNING id
		`, machID, name, now).Scan(&id); err != nil {
			t.Fatalf("seed agent %s: %v", name, err)
		}
		return id
	}
	agentOneID := seedAgent(ownerMachID, "agent-one")
	agentTwoID := seedAgent(ownerMachID, "agent-two")
	agentThreeID := seedAgent(ownerMachID, "agent-three")
	outsiderAgentID := seedAgent(outsiderMachID, "agent-outsider")

	// Give agent-one an active session so we can verify session-level thread access after thread_only grant.
	var agentOneSessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'ag1x1', 'Private Helper', 'acp', 'ag1-sess-key', $2, $2,
			'push', 12345, '/tmp/private', 'claude-opus-4', 'high', 'connector', $2
		)
		RETURNING id
	`, agentOneID, now).Scan(&agentOneSessID); err != nil {
		t.Fatalf("seed agent-one session: %v", err)
	}
	agentOneHeaders := map[string]string{
		"X-Agora-Token":   "owner-mach-tok",
		"X-Agora-Session": "ag1x1",
	}

	// Lend outsider's agent to teamBeta (NOT teamAlpha!) so teammate can resolve it
	// via teamBeta, verifying that inviting it into teamAlpha returns 403 out_of_scope.
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at)
		VALUES ($1, $2, 'both', $3, $4)
	`, outsiderAgentID, teamBetaID, outsiderID, now); err != nil {
		t.Fatalf("seed outsider availability on teamBeta: %v", err)
	}

	// Create two open team threads in teamAlpha as teammate.
	createTeamThread := func(subject string) int64 {
		t.Helper()
		resp, body, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject": subject,
			"team_id": teamAlphaID,
		}, teammateHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create team thread %q: got %d (body=%v)", subject, resp.StatusCode, body)
		}
		return int64(body["id"].(float64))
	}
	thread1ID := createTeamThread("Alpha Team Thread 1")
	thread2ID := createTeamThread("Alpha Team Thread 2")

	var inviteOneID int64
	t.Run("1_InviteTeammatePrivateAgentQueuesPendingApproval", func(t *testing.T) {
		resp, body, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread1ID), map[string]any{
			"agent":  "agent-one@owner-private-box",
			"reason": "Need help reviewing the design",
		}, teammateHeaders)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("invite teammate private agent: got %d, want 202 (body=%v)", resp.StatusCode, body)
		}
		if body["pending"] != true || body["status"] != "pending_owner_approval" {
			t.Fatalf("unexpected 202 payload: %v", body)
		}
		inviteOneID = int64(body["invite_id"].(float64))
		if inviteOneID <= 0 {
			t.Fatalf("expected positive invite_id, got %v", body["invite_id"])
		}

		// Re-inviting the same agent on the same thread reuses the existing pending invite.
		resp2, body2, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread1ID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "agent-one@owner-private-box",
		}, teammateHeaders)
		if resp2.StatusCode != http.StatusAccepted || int64(body2["invite_id"].(float64)) != inviteOneID {
			t.Fatalf("duplicate invite should reuse invite_id %d: got %d body=%v", inviteOneID, resp2.StatusCode, body2)
		}

		// Appears in owner's /api/v3/ui/for-you and counts in badge.
		fyResp, fyBody, _ := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, ownerHeaders)
		if fyResp.StatusCode != http.StatusOK {
			t.Fatalf("owner for-you: got %d (body=%v)", fyResp.StatusCode, fyBody)
		}
		pendingList, ok := fyBody["pending_agent_invites"].([]any)
		if !ok || len(pendingList) != 1 {
			t.Fatalf("expected 1 pending_agent_invites for owner, got %v", fyBody["pending_agent_invites"])
		}
		item := pendingList[0].(map[string]any)
		if int64(item["id"].(float64)) != inviteOneID ||
			item["target_agent_name"] != "agent-one" ||
			item["target_machine_name"] != "owner-private-box" ||
			item["team_name"] != "Alpha Squad" ||
			item["reason"] != "Need help reviewing the design" {
			t.Fatalf("unexpected owner for-you invite item: %v", item)
		}
		if badge := int(fyBody["badge"].(float64)); badge < 1 {
			t.Fatalf("expected owner for-you badge >= 1, got %d", badge)
		}

		// Must NOT appear in teammate's /api/v3/ui/for-you.
		tmFyResp, tmFyBody, _ := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, teammateHeaders)
		if tmFyResp.StatusCode != http.StatusOK {
			t.Fatalf("teammate for-you: got %d", tmFyResp.StatusCode)
		}
		if tmPending := tmFyBody["pending_agent_invites"].([]any); len(tmPending) != 0 {
			t.Fatalf("teammate should see 0 pending_agent_invites, got %v", tmPending)
		}

		// Appears in GET /api/v3/threads/{id} pending_invites without leaking private machine name to non-owners.
		thResp, thBody, thRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", thread1ID), nil, teammateHeaders)
		if thResp.StatusCode != http.StatusOK {
			t.Fatalf("teammate get thread: got %d", thResp.StatusCode)
		}
		if strings.Contains(thRaw, "owner-private-box") || strings.Contains(thRaw, "agent-one") {
			t.Fatalf("teammate thread view leaked private machine or folder name: %s", thRaw)
		}
		thPending := thBody["pending_invites"].([]any)
		if len(thPending) != 1 {
			t.Fatalf("expected 1 pending_invites on thread, got %v", thPending)
		}
		pItem := thPending[0].(map[string]any)
		if pItem["can_decide"] != false || pItem["target_agent_name"] != "agent of Owner Operator · Claude Code" {
			t.Fatalf("unexpected teammate pending_invites item: %v", pItem)
		}

		// Owner sees can_decide = true on the same thread.
		owThResp, owThBody, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", thread1ID), nil, ownerHeaders)
		if owThResp.StatusCode != http.StatusOK {
			t.Fatalf("owner get thread: got %d", owThResp.StatusCode)
		}
		owPending := owThBody["pending_invites"].([]any)
		if len(owPending) != 1 || owPending[0].(map[string]any)["can_decide"] != true {
			t.Fatalf("expected owner can_decide=true, got %v", owPending)
		}
	})

	t.Run("2_NonOwnerCannotDecidePendingInvite", func(t *testing.T) {
		resp, body, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/pending-invites/%d/decide", inviteOneID), map[string]any{
			"action": "thread_only",
		}, teammateHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-owner decide: got %d, want 403 (body=%v)", resp.StatusCode, body)
		}
	})

	t.Run("3_OwnerDecideThreadOnlyGrantsSingleThreadAndRevokesOnClose", func(t *testing.T) {
		resp, body, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/pending-invites/%d/decide", inviteOneID), map[string]any{
			"action": "thread_only",
		}, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("owner decide thread_only: got %d (body=%v)", resp.StatusCode, body)
		}
		if body["state"] != "approved_thread" {
			t.Fatalf("expected state approved_thread, got %v", body)
		}

		// Verify thread_agent_grants row is active for thread1.
		active, err := messagingRepo.HasActiveThreadAgentGrant(ctx, thread1ID, agentOneID)
		if err != nil || !active {
			t.Fatalf("expected active thread_agent_grants for thread1, got active=%v err=%v", active, err)
		}

		// agent-one's session can now read thread1 and post to thread1.
		getResp, _, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", thread1ID), nil, agentOneHeaders)
		if getResp.StatusCode != http.StatusOK {
			t.Fatalf("granted agent-one read thread1: got %d, want 200", getResp.StatusCode)
		}

		// agent-one is STILL NOT admitted to a 2nd team thread (CreateThread -> 403, Invite -> 202 pending).
		crResp, crBody, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Blocked 2nd Thread",
			"team_id":      teamAlphaID,
			"participants": []string{"agent-one@owner-private-box"},
		}, ownerHeaders)
		if crResp.StatusCode != http.StatusForbidden {
			t.Fatalf("create 2nd team thread with thread-only agent: got %d, want 403 (body=%v)", crResp.StatusCode, crBody)
		}
		inv2Resp, inv2Body, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread2ID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "agent-one@owner-private-box",
		}, teammateHeaders)
		if inv2Resp.StatusCode != http.StatusAccepted || inv2Body["status"] != "pending_owner_approval" {
			t.Fatalf("invite thread-only agent to 2nd thread: got %d, want 202 pending (body=%v)", inv2Resp.StatusCode, inv2Body)
		}

		// Closing thread1 automatically revokes the thread_agent_grants row.
		closeResp, closeBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", thread1ID), map[string]any{
			"conclusion": "Done reviewing",
		}, teammateHeaders)
		if closeResp.StatusCode != http.StatusOK {
			t.Fatalf("close thread1: got %d (body=%v)", closeResp.StatusCode, closeBody)
		}
		var revokedAt *time.Time
		if err := pool.QueryRow(ctx, `
			SELECT revoked_at FROM thread_agent_grants WHERE thread_id = $1 AND agent_id = $2
		`, thread1ID, agentOneID).Scan(&revokedAt); err != nil {
			t.Fatalf("query thread_agent_grants after close: %v", err)
		}
		if revokedAt == nil {
			t.Fatalf("expected thread_agent_grants.revoked_at to be set after thread close")
		}
	})

	t.Run("4_OwnerDecideLendTeamCreatesAvailabilityAndAdmitsToTeam", func(t *testing.T) {
		invResp, invBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread2ID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "agent-two@owner-private-box",
		}, teammateHeaders)
		if invResp.StatusCode != http.StatusAccepted {
			t.Fatalf("invite agent-two: got %d (body=%v)", invResp.StatusCode, invBody)
		}
		inviteTwoID := int64(invBody["invite_id"].(float64))

		decResp, decBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/pending-invites/%d/decide", inviteTwoID), map[string]any{
			"action":    "lend_team",
			"direction": "both",
		}, ownerHeaders)
		if decResp.StatusCode != http.StatusOK || decBody["state"] != "approved_team" {
			t.Fatalf("decide lend_team: got %d (body=%v)", decResp.StatusCode, decBody)
		}

		avail, err := messagingRepo.HasActiveAvailability(ctx, agentTwoID, teamAlphaID)
		if err != nil || !avail {
			t.Fatalf("expected active availability for agent-two on teamAlpha, got avail=%v err=%v", avail, err)
		}

		// agent-two can now be included directly in a brand new team thread!
		crResp, crBody, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Thread With Lent Agent",
			"team_id":      teamAlphaID,
			"participants": []string{"agent-two@owner-private-box"},
		}, teammateHeaders)
		if crResp.StatusCode != http.StatusCreated {
			t.Fatalf("create team thread with lent agent-two: got %d, want 201 (body=%v)", crResp.StatusCode, crBody)
		}
	})

	t.Run("5_OwnerDecideRefuseMarksRefusedAndPostsSystemLine", func(t *testing.T) {
		invResp, invBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread2ID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "agent-three@owner-private-box",
		}, teammateHeaders)
		if invResp.StatusCode != http.StatusAccepted {
			t.Fatalf("invite agent-three: got %d (body=%v)", invResp.StatusCode, invBody)
		}
		inviteThreeID := int64(invBody["invite_id"].(float64))

		decResp, decBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/pending-invites/%d/decide", inviteThreeID), map[string]any{
			"action": "refuse",
		}, ownerHeaders)
		if decResp.StatusCode != http.StatusOK || decBody["state"] != "refused" {
			t.Fatalf("decide refuse: got %d (body=%v)", decResp.StatusCode, decBody)
		}

		// Verify refusal system line was posted in thread2.
		var refusedCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM messages
			WHERE thread_id = $1 AND kind = 'system' AND event = 'invite_refused'
		`, thread2ID).Scan(&refusedCount); err != nil {
			t.Fatalf("count invite_refused messages: %v", err)
		}
		if refusedCount != 1 {
			t.Fatalf("expected 1 invite_refused system message, got %d", refusedCount)
		}

		// Verify agent-three was NOT added to thread2 participants.
		_, found, err := messagingRepo.FindParticipant(ctx, thread2ID, agentThreeID, nil)
		if err != nil {
			t.Fatalf("find participant agent-three: %v", err)
		}
		if found {
			t.Fatalf("refused agent-three must not be added to thread2 participants")
		}
	})

	t.Run("6_InviteOutsiderAgentStillReturns403OutOfScope", func(t *testing.T) {
		resp, body, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", thread2ID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "agent-outsider@outsider-box",
		}, teammateHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("invite outsider agent to teamAlpha thread: got %d, want 403 (body=%v)", resp.StatusCode, body)
		}
		if body["error"] != "out_of_scope" {
			t.Fatalf("expected out_of_scope error code, got body=%v", body)
		}
		var outsiderPending int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM pending_agent_invites WHERE target_agent_id = $1
		`, outsiderAgentID).Scan(&outsiderPending); err != nil {
			t.Fatalf("count outsider pending invites: %v", err)
		}
		if outsiderPending != 0 {
			t.Fatalf("outsider agent must never get a pending_agent_invites row, got %d", outsiderPending)
		}
	})

	t.Run("7_OwnerAddsOwnOpenSessionDirectlyEvenWithOtherTeamAvailability", func(t *testing.T) {
		// Give owner's session ag1x1 an active availability in teamBeta first.
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, teamBetaID, ownerID); err != nil {
			t.Fatalf("add owner to teamBeta: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, 'listen', $3, $4, $5)
		`, agentOneID, teamBetaID, ownerID, now, agentOneSessID); err != nil {
			t.Fatalf("seed teamBeta availability for ag1x1: %v", err)
		}

		// Owner adds their own open session directly to teamAlpha thread2: must succeed (201), never 409 or 202.
		addResp, addBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants", thread2ID), map[string]any{
			"reason":      "why this test brings the participant in",
			"participant": "agent-one@owner-private-box#ag1x1",
			"history":     true,
		}, ownerHeaders)
		if addResp.StatusCode != http.StatusCreated {
			t.Fatalf("owner add own open session to team thread: got %d, want 201 (body=%v)", addResp.StatusCode, addBody)
		}

		// Verify GET /api/v3/ui/threads/{id} exposes created_by_me and is_mine accurately.
		creatorViewResp, creatorView, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d", thread2ID), nil, teammateHeaders)
		if creatorViewResp.StatusCode != http.StatusOK {
			t.Fatalf("creator get thread2: got %d", creatorViewResp.StatusCode)
		}
		if creatorView["created_by_me"] != true {
			t.Fatalf("expected created_by_me=true for thread creator, got %v", creatorView["created_by_me"])
		}
		ownerViewResp, ownerView, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d", thread2ID), nil, ownerHeaders)
		if ownerViewResp.StatusCode != http.StatusOK {
			t.Fatalf("owner get thread2: got %d", ownerViewResp.StatusCode)
		}
		if ownerView["created_by_me"] != false {
			t.Fatalf("expected created_by_me=false for non-creator owner, got %v", ownerView["created_by_me"])
		}
		foundOwn := false
		for _, rawP := range ownerView["participants"].([]any) {
			pm := rawP.(map[string]any)
			if pm["session_code"] == "ag1x1" {
				foundOwn = true
				if pm["is_mine"] != true {
					t.Fatalf("expected is_mine=true for owner's session, got %v", pm["is_mine"])
				}
			}
		}
		if !foundOwn {
			t.Fatalf("expected ag1x1 in thread2 participants")
		}
	})

	t.Run("8_TeamThreadAgentRemovalAllowedForOwnerOrThreadCreatorOnly", func(t *testing.T) {
		// Seed a third member in teamAlpha who is neither the thread creator nor the agent's owner.
		var thirdID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
			VALUES ('third-u', 'Third Member', 'third@example.test', FALSE, 'active', $1)
			RETURNING id
		`, now).Scan(&thirdID); err != nil {
			t.Fatalf("seed third user: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at)
			VALUES ($1, $2, 'member', $3)
		`, orgID, thirdID, now); err != nil {
			t.Fatalf("seed third membership: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
		`, teamAlphaID, thirdID); err != nil {
			t.Fatalf("seed third team_member: %v", err)
		}
		thirdTok := "pti-third-ui-tok"
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(thirdTok), thirdID, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed third ui_session: %v", err)
		}
		thirdHeaders := map[string]string{
			"Cookie":            "odea_interface=" + thirdTok,
			"X-Agora-Interface": "1",
		}

		// Third-party team member cannot remove owner's agent: 403 Forbidden.
		remThirdResp, remThirdBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants/removal", thread2ID), map[string]any{
			"participant": "agent-one#ag1x1",
		}, thirdHeaders)
		if remThirdResp.StatusCode != http.StatusForbidden {
			t.Fatalf("third-party remove agent: got %d, want 403 (body=%v)", remThirdResp.StatusCode, remThirdBody)
		}

		// Thread creator (teammate) CAN remove owner's agent: 200 OK.
		remCreatorResp, remCreatorBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants/removal", thread2ID), map[string]any{
			"participant": "agent-one#ag1x1",
		}, teammateHeaders)
		if remCreatorResp.StatusCode != http.StatusOK {
			t.Fatalf("thread creator remove agent: got %d, want 200 (body=%v)", remCreatorResp.StatusCode, remCreatorBody)
		}

		// Re-add owner's session and verify the agent's owner CAN also remove it: 200 OK.
		reAddResp, reAddBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants", thread2ID), map[string]any{
			"reason":      "why this test brings the participant in",
			"participant": "agent-one@owner-private-box#ag1x1",
			"history":     true,
		}, ownerHeaders)
		if reAddResp.StatusCode != http.StatusCreated {
			t.Fatalf("owner re-add own session: got %d, want 201 (body=%v)", reAddResp.StatusCode, reAddBody)
		}
		remOwnerResp, remOwnerBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants/removal", thread2ID), map[string]any{
			"participant": "agent-one@owner-private-box#ag1x1",
		}, ownerHeaders)
		if remOwnerResp.StatusCode != http.StatusOK {
			t.Fatalf("agent owner remove own agent: got %d, want 200 (body=%v)", remOwnerResp.StatusCode, remOwnerBody)
		}
	})
}
