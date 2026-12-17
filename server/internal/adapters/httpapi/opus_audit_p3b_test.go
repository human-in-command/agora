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

func TestOpusAuditP3BFixesIntegration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC))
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

	// Seed User 1 (platform admin) and User 2 (regular member).
	var user1ID, user2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('p3b-admin', 'Admin User', 'p3b-admin@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&user1ID); err != nil {
		t.Fatalf("seed user1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('p3b-member', 'Member User', 'p3b-member@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&user2ID); err != nil {
		t.Fatalf("seed user2: %v", err)
	}

	user1UITok := "p3b-user1-ui-token"
	user2UITok := "p3b-user2-ui-token"
	for _, pair := range []struct {
		uid int64
		tok string
	}{
		{user1ID, user1UITok},
		{user2ID, user2UITok},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(pair.tok), pair.uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session: %v", err)
		}
	}
	user1Headers := map[string]string{
		"Cookie":            "odea_interface=" + user1UITok,
		"X-Agora-Interface": "1",
	}
	user2Headers := map[string]string{
		"Cookie":            "odea_interface=" + user2UITok,
		"X-Agora-Interface": "1",
	}

	// Seed organization and shared team for User 1 and User 2.
	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at)
		VALUES ('P3B Org', $1)
		RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, created_at)
		VALUES ($1, 'shared-team', $2)
		RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	for _, uid := range []int64{user1ID, user2ID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at)
			VALUES ($1, $2, 'member', $3)
		`, orgID, uid, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id)
			VALUES ($1, $2)
		`, teamID, uid); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}
	}

	// Seed User 1's machine, token, agent, and two open sessions (one to share, one private).
	var mach1ID, mach2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('secret-workstation', $1, 'machine', FALSE, $2)
		RETURNING id
	`, user1ID, now).Scan(&mach1ID); err != nil {
		t.Fatalf("seed machine1: %v", err)
	}
	mach1Tok := "p3b-mach1-token"
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, mach1ID, app.SHA256Hex(mach1Tok), now); err != nil {
		t.Fatalf("seed machine1 token: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('member-laptop', $1, 'machine', FALSE, $2)
		RETURNING id
	`, user2ID, now).Scan(&mach2ID); err != nil {
		t.Fatalf("seed machine2: %v", err)
	}
	mach2Tok := "p3b-mach2-token"
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, mach2ID, app.SHA256Hex(mach2Tok), now); err != nil {
		t.Fatalf("seed machine2 token: %v", err)
	}

	var agent1ID, agent2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'worker-one', 'claude', 'secret-repo', $2, $2)
		RETURNING id
	`, mach1ID, now).Scan(&agent1ID); err != nil {
		t.Fatalf("seed agent1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'worker-two', 'codex', 'member-repo', $2, $2)
		RETURNING id
	`, mach2ID, now).Scan(&agent2ID); err != nil {
		t.Fatalf("seed agent2: %v", err)
	}

	var sess1SharedID, sess1PrivateID, sess2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'a1b2c', 'Shared Helper', 'acp', 'secret-session-key-1', $2, $2,
			'push', 98765, '/home/secret/private-project', 'claude-opus-4', 'high', 'connector', $2
		)
		RETURNING id
	`, agent1ID, now).Scan(&sess1SharedID); err != nil {
		t.Fatalf("seed sess1Shared: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'c3d4e', 'Private Side Session', 'acp', 'secret-session-key-2', $2, $2,
			'push', 54321, '/home/secret/other-project', 'claude-sonnet-4', 'medium', 'connector', $2
		)
		RETURNING id
	`, agent1ID, now).Scan(&sess1PrivateID); err != nil {
		t.Fatalf("seed sess1Private: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'e5f6g', 'Member Worker', 'acp', 'member-session-key', $2, $2,
			'push', 11111, '/home/member/app', 'gpt-5', 'low', 'connector', $2
		)
		RETURNING id
	`, agent2ID, now).Scan(&sess2ID); err != nil {
		t.Fatalf("seed sess2: %v", err)
	}

	// Populate rich metrics, tokens, activity, and presence on sess1Shared.
	if _, err := pool.Exec(ctx, `
		INSERT INTO session_metrics (
			session_id, context_used, context_max, nature, metric_state,
			measured_at, measured_for,
			tokens_input, tokens_output, tokens_cache_read, tokens_cache_write,
			tokens_request_count, tokens_at
		)
		VALUES ($1, 42000, 200000, 'fill', 'ok', $2, $2, 12000, 3400, 500, 100, 7, $2)
	`, sess1SharedID, now); err != nil {
		t.Fatalf("seed session_metrics: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_minutes (
			session_id, minute, working_seconds, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, requests
		)
		VALUES ($1, $2, 45, 12000, 3400, 500, 100, 7)
	`, sess1SharedID, now.Truncate(time.Minute)); err != nil {
		t.Fatalf("seed activity_minutes: %v", err)
	}
	inTurnTrue := true
	if err := ephemeral.UpsertPresence(ctx, ports.SessionPresence{
		SessionID:      sess1SharedID,
		Presence:       "busy",
		PresenceNote:   "working on secret feature",
		PresenceAt:     &now,
		ActivityState:  "working",
		ActivityDetail: "editing",
		ActivityAt:     &now,
		ActivitySince:  &now,
		InTurn:         &inTurnTrue,
		LastSeenAt:     now,
		LastPulseAt:    &now,
		PulseState:     "alive_busy",
	}, 5*time.Minute); err != nil {
		t.Fatalf("set session presence: %v", err)
	}

	// 1. ActorMachine and ActorSession MUST NOT inherit PlatformAdmin even when owner is platform_admin.
	t.Run("MachineAndSessionNeverInheritPlatformAdmin", func(t *testing.T) {
		opActor, err := authSvc.ResolveActor(ctx, app.NewAuthCredentials("", "", user1UITok, true, "", "127.0.0.1", "test"))
		if err != nil {
			t.Fatalf("auth operator: %v", err)
		}
		if opActor.Kind != domain.ActorOperator || !opActor.PlatformAdmin {
			t.Fatalf("expected operator with PlatformAdmin=true, got kind=%s admin=%v", opActor.Kind, opActor.PlatformAdmin)
		}

		machActor, err := authSvc.ResolveActor(ctx, app.NewAuthCredentials(mach1Tok, "", "", false, "", "127.0.0.1", "test"))
		if err != nil {
			t.Fatalf("auth machine: %v", err)
		}
		if machActor.Kind != domain.ActorMachine {
			t.Fatalf("expected ActorMachine, got %s", machActor.Kind)
		}
		if machActor.PlatformAdmin {
			t.Fatalf("ActorMachine must have PlatformAdmin=false even for platform_admin owner")
		}

		sessActor, err := authSvc.ResolveActor(ctx, app.NewAuthCredentials(mach1Tok, "a1b2c", "", false, "", "127.0.0.1", "test"))
		if err != nil {
			t.Fatalf("auth session: %v", err)
		}
		if sessActor.Kind != domain.ActorSession {
			t.Fatalf("expected ActorSession, got %s", sessActor.Kind)
		}
		if sessActor.PlatformAdmin {
			t.Fatalf("ActorSession must have PlatformAdmin=false even for platform_admin owner")
		}
	})

	// 2. Team thread admission requires active availability for non-human agents.
	var sharedTeamThreadID int64
	t.Run("TeamThreadAdmissionRequiresAvailability", func(t *testing.T) {
		// Creating a team thread with an agent lacking availability must return 403.
		resp, body, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Blocked Team Thread",
			"team_id":      teamID,
			"participants": []string{"worker-one@secret-workstation#a1b2c"},
		}, user1Headers)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("create team thread without availability: got %d, want 403 (body=%v)", resp.StatusCode, body)
		}

		// Create a team thread with just the human creator, then try inviting the unavailable agent:
		// because the agent's owner is a member of the team, it queues a 202 pending owner approval
		// instead of admitting the agent immediately.
		resp, body, _ = doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject": "Shared Team Thread",
			"team_id": teamID,
		}, user1Headers)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create human-only team thread: got %d (body=%v)", resp.StatusCode, body)
		}
		sharedTeamThreadID = int64(body["id"].(float64))

		// Another team member (user2) inviting user1's unavailable agent queues 202 pending_owner_approval.
		invResp, invBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", sharedTeamThreadID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "worker-one@secret-workstation",
		}, user2Headers)
		if invResp.StatusCode != http.StatusAccepted || invBody["status"] != "pending_owner_approval" {
			t.Fatalf("invite unavailable team-member agent to team thread: got %d, want 202 pending_owner_approval (body=%v)", invResp.StatusCode, invBody)
		}

		// Grant an active availability bound to worker-one's liaison session in shared-team.
		if _, err := pool.Exec(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, 'both', $3, $4, $5)
		`, agent1ID, teamID, user1ID, now, sess1SharedID); err != nil {
			t.Fatalf("grant availability: %v", err)
		}

		// Now inviting the explicit session a1b2c succeeds.
		invResp, invBody, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", sharedTeamThreadID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "worker-one@secret-workstation#a1b2c",
		}, user1Headers)
		if invResp.StatusCode != http.StatusOK && invResp.StatusCode != http.StatusCreated {
			t.Fatalf("invite available agent to team thread: got %d (body=%v)", invResp.StatusCode, invBody)
		}

		// Creating a new team thread with the available agent also succeeds (201).
		resp, body, _ = doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Admitted Team Thread",
			"team_id":      teamID,
			"participants": []string{"worker-one@secret-workstation#a1b2c"},
		}, user1Headers)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create team thread with availability: got %d, want 201 (body=%v)", resp.StatusCode, body)
		}
	})

	// 3. PlatformAdmin User 1 cannot see User 2's personal threads or resolve/invite User 2's sessions.
	t.Run("PlatformAdminCrossAccountIsolation", func(t *testing.T) {
		// User 2 creates a personal thread.
		resp, body, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "User2 Private Personal Thread",
			"participants": []string{"worker-two@member-laptop#e5f6g"},
		}, user2Headers)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("user2 create personal thread: got %d (body=%v)", resp.StatusCode, body)
		}
		user2PersonalThreadID := int64(body["id"].(float64))

		// PlatformAdmin User 1 lists threads -> must NOT contain User 2's personal thread.
		listResp, listBody, _ := doJSON(http.MethodGet, "/api/v3/threads", nil, user1Headers)
		if listResp.StatusCode != http.StatusOK {
			t.Fatalf("user1 list threads: got %d (body=%v)", listResp.StatusCode, listBody)
		}
		for _, raw := range listBody["items"].([]any) {
			item := raw.(map[string]any)
			if int64(item["id"].(float64)) == user2PersonalThreadID {
				t.Fatalf("platform_admin user1 leaked user2 personal thread %d in GET /api/v3/threads", user2PersonalThreadID)
			}
		}

		// PlatformAdmin User 1 cannot resolve or invite User 2's session (no availability granted).
		invResp, invBody, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", sharedTeamThreadID), map[string]any{
			"reason": "why this test brings the participant in",
			"agent":  "worker-two@member-laptop#e5f6g",
		}, user1Headers)
		if invResp.StatusCode != http.StatusNotFound && invResp.StatusCode != http.StatusForbidden {
			t.Fatalf("platform_admin user1 invite user2 session: got %d, want 404 or 403 (body=%v)", invResp.StatusCode, invBody)
		}

		// User 1 also cannot create a personal thread inviting User 2's agent/session.
		crResp, crBody, _ := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Cross-account personal attempt",
			"participants": []string{"worker-two@member-laptop"},
		}, user1Headers)
		if crResp.StatusCode != http.StatusNotFound && crResp.StatusCode != http.StatusForbidden {
			t.Fatalf("platform_admin user1 resolve user2 agent: got %d, want 404 or 403 (body=%v)", crResp.StatusCode, crBody)
		}
	})

	// 4. User 2 calling /ui/overview, /api/v3/pulse, and /api/v3/activity sees safe live status
	// for User 1's explicitly participating session, with private metadata redacted and zero other sessions.
	t.Run("SharedSessionMetadataRedactionAndExplicitMatching", func(t *testing.T) {
		forbiddenSubstrings := []string{
			"secret-workstation",
			"secret-repo",
			"/home/secret/private-project",
			"claude-opus-4",
			"working on secret feature",
			"secret-session-key-1",
			"98765",
			"c3d4e",
			"Private Side Session",
			"secret-session-key-2",
		}

		assertNoLeak := func(endpoint, raw string) {
			t.Helper()
			for _, bad := range forbiddenSubstrings {
				if strings.Contains(raw, bad) {
					t.Errorf("%s leaked forbidden value %q in response: %s", endpoint, bad, raw)
				}
			}
		}

		// 4a. GET /api/v3/ui/overview
		ovResp, ovBody, ovRaw := doJSON(http.MethodGet, "/api/v3/ui/overview", nil, user2Headers)
		if ovResp.StatusCode != http.StatusOK {
			t.Fatalf("user2 GET /api/v3/ui/overview: got %d (body=%v)", ovResp.StatusCode, ovBody)
		}
		assertNoLeak("/api/v3/ui/overview", ovRaw)

		ovWindow := ovBody["window"].(map[string]any)
		var foundOv bool
		for _, raw := range ovWindow["sessions"].([]any) {
			s := raw.(map[string]any)
			if s["code"] == "a1b2c" {
				foundOv = true
				if s["state"] != "busy" {
					t.Errorf("/ui/overview a1b2c state=%v, want busy", s["state"])
				}
				if s["model"] != nil || s["effort"] != nil || s["metrics"] != nil || s["presence_note"] != nil {
					t.Errorf("/ui/overview a1b2c did not redact private fields: model=%v effort=%v metrics=%v presence_note=%v",
						s["model"], s["effort"], s["metrics"], s["presence_note"])
				}
				if s["repo"] != "" {
					t.Errorf("/ui/overview a1b2c repo=%v, want empty", s["repo"])
				}
			}
		}
		if !foundOv {
			t.Fatalf("/ui/overview did not include shared participating session a1b2c: %s", ovRaw)
		}

		// 4b. GET /api/v3/pulse
		pResp, pBody, pRaw := doJSON(http.MethodGet, "/api/v3/pulse", nil, user2Headers)
		if pResp.StatusCode != http.StatusOK {
			t.Fatalf("user2 GET /api/v3/pulse: got %d (body=%v)", pResp.StatusCode, pBody)
		}
		assertNoLeak("/api/v3/pulse", pRaw)

		var foundPulse bool
		for _, raw := range pBody["items"].([]any) {
			item := raw.(map[string]any)
			if item["name"] == "worker-one" {
				if item["machine"] != "" || item["repo"] != "" {
					t.Errorf("/api/v3/pulse worker-one machine=%v repo=%v, want empty", item["machine"], item["repo"])
				}
				sessList := item["sessions"].([]any)
				if len(sessList) != 1 {
					t.Fatalf("/api/v3/pulse worker-one sessions count=%d, want 1 (only a1b2c)", len(sessList))
				}
				s := sessList[0].(map[string]any)
				if s["code"] == "a1b2c" {
					foundPulse = true
					if s["state"] != "busy" {
						t.Errorf("/api/v3/pulse a1b2c state=%v, want busy", s["state"])
					}
					if s["metrics"] != nil || s["presence_note"] != nil || s["pid"] != nil || s["cwd"] != nil || s["session_key"] != "" {
						t.Errorf("/api/v3/pulse a1b2c did not redact private fields: %v", s)
					}
				}
			}
		}
		if !foundPulse {
			t.Fatalf("/api/v3/pulse did not include shared participating session a1b2c: %s", pRaw)
		}

		// 4c. GET /api/v3/activity
		aResp, aBody, aRaw := doJSON(http.MethodGet, "/api/v3/activity", nil, user2Headers)
		if aResp.StatusCode != http.StatusOK {
			t.Fatalf("user2 GET /api/v3/activity: got %d (body=%v)", aResp.StatusCode, aBody)
		}
		assertNoLeak("/api/v3/activity", aRaw)

		var foundAct bool
		for _, rawM := range aBody["machines"].([]any) {
			m := rawM.(map[string]any)
			for _, rawS := range m["sessions"].([]any) {
				s := rawS.(map[string]any)
				if s["code"] == "a1b2c" {
					foundAct = true
					if m["machine"] != "" {
						t.Errorf("/api/v3/activity a1b2c machine=%v, want empty", m["machine"])
					}
					if s["in_turn"] != true {
						t.Errorf("/api/v3/activity a1b2c in_turn=%v, want true", s["in_turn"])
					}
					actObj, ok := s["activity"].(map[string]any)
					if !ok || actObj["state"] != "working" {
						t.Errorf("/api/v3/activity a1b2c activity=%v, want state=working", s["activity"])
					}
					if s["repo"] != "" || s["tokens"] != nil || s["last_hour"] != nil || s["why_not"] != nil {
						t.Errorf("/api/v3/activity a1b2c did not redact private fields: %v", s)
					}
				}
			}
		}
		if !foundAct {
			t.Fatalf("/api/v3/activity did not include shared participating session a1b2c: %s", aRaw)
		}
	})
}
