package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestUIOverviewLiaisonsAndSharingParityPG(t *testing.T) {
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
		Ephemeral:     ephemeral,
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

	// Seed users: owner, teammate without machine, guest, and a solo user with only a default team.
	var ownerID, teammateID, guestID, soloID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('studio-owner', 'Studio Owner', 'owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('design-partner', 'Design Partner', 'partner@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&teammateID); err != nil {
		t.Fatalf("seed teammate: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('external-guest', 'External Guest', 'guest@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&guestID); err != nil {
		t.Fatalf("seed guest: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('solo-user', 'Solo User', 'solo@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&soloID); err != nil {
		t.Fatalf("seed solo user: %v", err)
	}

	makeHeaders := func(uid int64, tok string) map[string]string {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(tok), uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session: %v", err)
		}
		return map[string]string{
			"Cookie":            "agora_interface=" + tok,
			"X-Agora-Interface": "1",
		}
	}
	ownerHeaders := makeHeaders(ownerID, "tok-owner")
	teammateHeaders := makeHeaders(teammateID, "tok-teammate")
	guestHeaders := makeHeaders(guestID, "tok-guest")
	soloHeaders := makeHeaders(soloID, "tok-solo")

	// Seed solo organization with only a default team and no sharing (tests D3 gating).
	var soloOrgID, soloDefaultTeamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Solo Org', $1) RETURNING id
	`, now).Scan(&soloOrgID); err != nil {
		t.Fatalf("seed solo org: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'General', TRUE, $2) RETURNING id
	`, soloOrgID, now).Scan(&soloDefaultTeamID); err != nil {
		t.Fatalf("seed solo default team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'owner', $3)
	`, soloOrgID, soloID, now); err != nil {
		t.Fatalf("seed solo membership: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
	`, soloDefaultTeamID, soloID); err != nil {
		t.Fatalf("seed solo team_member: %v", err)
	}

	// Seed shared organization with default team + non-default shared team.
	var orgID, defaultTeamID, sharedTeamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Studio Org', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'General', TRUE, $2) RETURNING id
	`, orgID, now).Scan(&defaultTeamID); err != nil {
		t.Fatalf("seed default team: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Game Creators', FALSE, $2) RETURNING id
	`, orgID, now).Scan(&sharedTeamID); err != nil {
		t.Fatalf("seed shared team: %v", err)
	}

	for _, m := range []struct {
		uid  int64
		role string
	}{
		{ownerID, "owner"},
		{teammateID, "member"},
		{guestID, "guest"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, $3, $4)
		`, orgID, m.uid, m.role, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
		`, sharedTeamID, m.uid); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
	`, defaultTeamID, ownerID); err != nil {
		t.Fatalf("seed default team_member: %v", err)
	}

	// Seed owner's machine, human agents, lent/private/expired/revoked agents and sessions.
	// Note: teammate has NO machine at all.
	var ownerMachID, agoraMachID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at)
		VALUES ('secret-workstation', $1, 'machine', FALSE, FALSE, $2) RETURNING id
	`, ownerID, now).Scan(&ownerMachID); err != nil {
		t.Fatalf("seed owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at)
		VALUES ('agora-virtual', $1, 'application', FALSE, TRUE, $2) RETURNING id
	`, teammateID, now).Scan(&agoraMachID); err != nil {
		t.Fatalf("seed virtual machine: %v", err)
	}

	var lentAgentID, privateAgentID, expiredAgentID, revokedAgentID, teammateHumanAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'lent-agent', 'claude', 'secret-lent-repo', $2, $2) RETURNING id
	`, ownerMachID, now).Scan(&lentAgentID); err != nil {
		t.Fatalf("seed lent agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'private-agent', 'claude', 'secret-private-repo', $2, $2) RETURNING id
	`, ownerMachID, now).Scan(&privateAgentID); err != nil {
		t.Fatalf("seed private agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'expired-agent', 'codex', 'secret-expired-repo', $2, $2) RETURNING id
	`, ownerMachID, now).Scan(&expiredAgentID); err != nil {
		t.Fatalf("seed expired agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'revoked-agent', 'codex', 'secret-revoked-repo', $2, $2) RETURNING id
	`, ownerMachID, now).Scan(&revokedAgentID); err != nil {
		t.Fatalf("seed revoked agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, user_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, $2, 'design-partner', 'human', 'aucun', $3, $3) RETURNING id
	`, agoraMachID, teammateID, now).Scan(&teammateHumanAgentID); err != nil {
		t.Fatalf("seed teammate human agent: %v", err)
	}

	var liaisonSessID, privateSideSessID, vaultSessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'lia01', 'Liaison Role', 'acp', 'secret-sess-key', $2, $2,
			'push', 98765, '/home/secret/cwd', 'claude-opus-4', 'high', 'connector', $2
		) RETURNING id
	`, lentAgentID, now).Scan(&liaisonSessID); err != nil {
		t.Fatalf("seed liaison session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'prv02', 'Private Side Role', 'acp', 'secret-side-key', $2, $2,
			'push', 54321, '/home/secret/side', 'claude-sonnet-4', 'medium', 'connector', $2
		) RETURNING id
	`, lentAgentID, now).Scan(&privateSideSessID); err != nil {
		t.Fatalf("seed private side session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, adapter, session_key, started_at, last_seen_at,
			wake_mode, pid, cwd, model, reasoning, deliverer, deliverer_at
		)
		VALUES (
			$1, 'prv03', 'Vault Worker', 'acp', 'secret-vault-key', $2, $2,
			'push', 12345, '/home/secret/vault', 'claude-opus-4', 'high', 'connector', $2
		) RETURNING id
	`, privateAgentID, now).Scan(&vaultSessID); err != nil {
		t.Fatalf("seed vault session: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at, measured_for)
		VALUES ($1, 15000, 200000, 'fill', 'ok', $2, $2)
	`, liaisonSessID, now); err != nil {
		t.Fatalf("seed session metrics: %v", err)
	}
	if err := ephemeral.UpsertPresence(ctx, ports.SessionPresence{
		SessionID:    liaisonSessID,
		Presence:     "available",
		PresenceNote: "secret presence note",
		PresenceAt:   &now,
		LastSeenAt:   now,
		LastPulseAt:  &now,
		PulseState:   "alive_idle",
	}, 5*time.Minute); err != nil {
		t.Fatalf("seed presence: %v", err)
	}

	// Grant 1 active availability (with liaison_session_id), 1 expired, 1 revoked.
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5)
	`, lentAgentID, sharedTeamID, ownerID, now, liaisonSessID); err != nil {
		t.Fatalf("seed active availability: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, granted_at)
		VALUES ($1, $2, 'listen', $3, $4, $5)
	`, expiredAgentID, sharedTeamID, now.Add(-time.Hour), ownerID, now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("seed expired availability: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, revoked_at, revoked_by)
		VALUES ($1, $2, 'both', $3, $4, $5, $3)
	`, revokedAgentID, sharedTeamID, ownerID, now.Add(-2*time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatalf("seed revoked availability: %v", err)
	}

	// Seed threads: shared team thread, 1-on-1 participants-only team thread, and personal thread.
	var sharedThreadID, oneToOneThreadID, privateThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, scope, team_id, team_visibility, created_at, last_activity_at)
		VALUES ('Shared Design Thread', $3, 'open', 'team', $1, 'team', $2, $2)
		RETURNING id
	`, sharedTeamID, now, lentAgentID).Scan(&sharedThreadID); err != nil {
		t.Fatalf("seed shared thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, scope, team_id, team_visibility, created_at, last_activity_at)
		VALUES ('Private 1-on-1 Liaison', $3, 'open', 'team', $1, 'participants', $2, $2)
		RETURNING id
	`, sharedTeamID, now, lentAgentID).Scan(&oneToOneThreadID); err != nil {
		t.Fatalf("seed 1-on-1 thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, scope, owner_user_id, created_at, last_activity_at)
		VALUES ('Owner Private Vault', $3, 'open', 'personal', $1, $2, $2)
		RETURNING id
	`, ownerID, now, privateAgentID).Scan(&privateThreadID); err != nil {
		t.Fatalf("seed private thread: %v", err)
	}

	// Add participants and messages in the shared thread.
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4),
		       ($1, $5, NULL, 'member', $4),
		       ($6, $2, $3, 'member', $4),
		       ($7, $8, $9, 'member', $4)
	`, sharedThreadID, lentAgentID, liaisonSessID, now, teammateHumanAgentID, oneToOneThreadID, privateThreadID, privateAgentID, vaultSessID); err != nil {
		t.Fatalf("seed thread_participants: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, team_id, author_agent, author_session, kind, content, created_at)
		VALUES ($1, $6, $2, $3, 'message', 'Ready to help the team!', $4),
		       ($1, $6, $5, NULL, 'message', 'Thanks for joining!', $4)
	`, sharedThreadID, lentAgentID, liaisonSessID, now, teammateHumanAgentID, sharedTeamID); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	// 1. Solo user (default team only, no active sharing) -> D3 gate keeps orgs/teams/liaisons empty.
	t.Run("SoloUserDefaultTeamOnlyOmitsSharingMetadata", func(t *testing.T) {
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, soloHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("solo overview status=%d body=%s", resp.StatusCode, raw)
		}
		if liaisons, _ := body["liaisons"].([]any); len(liaisons) != 0 {
			t.Fatalf("expected empty liaisons for solo user, got %v", liaisons)
		}
		if orgs, _ := body["organizations"].([]any); len(orgs) != 0 {
			t.Fatalf("expected empty organizations for solo user, got %v", orgs)
		}
		if teams, _ := body["teams"].([]any); len(teams) != 0 {
			t.Fatalf("expected empty teams for solo user, got %v", teams)
		}
		sharing, _ := body["sharing"].(map[string]any)
		if sharing == nil || sharing["active"] != false {
			t.Fatalf("expected sharing.active=false for solo user, got %v", sharing)
		}
	})

	// 2. Owner sees active liaison, team ring metadata, shared thread sharing/external, and own private data.
	t.Run("OwnerOverviewIncludesLiaisonsAndSharing", func(t *testing.T) {
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("owner overview status=%d body=%s", resp.StatusCode, raw)
		}

		// Top-level liaisons must contain only the 1 active availability (not expired or revoked).
		liaisons, _ := body["liaisons"].([]any)
		if len(liaisons) != 1 {
			t.Fatalf("owner liaisons len=%d, want 1 (raw=%s)", len(liaisons), raw)
		}
		l0 := liaisons[0].(map[string]any)
		if l0["agent_name"] != "lent-agent" || l0["owner_display_name"] != "Studio Owner" || l0["is_mine"] != true {
			t.Fatalf("unexpected owner liaison entry: %v", l0)
		}
		if l0["listening"] != true || l0["opening"] != true || l0["open"] != true || l0["session_code"] != "lia01" {
			t.Fatalf("unexpected owner liaison state: %v", l0)
		}

		// Session liaisons on lia01.
		win := body["window"].(map[string]any)
		var foundLiaSess bool
		for _, item := range win["sessions"].([]any) {
			s := item.(map[string]any)
			if s["code"] == "lia01" {
				foundLiaSess = true
				sl, _ := s["liaisons"].([]any)
				if len(sl) != 1 {
					t.Fatalf("owner lia01 session.liaisons len=%d, want 1: %v", len(sl), sl)
				}
				tEntry := sl[0].(map[string]any)
				if tEntry["name"] != "Game Creators" || tEntry["organization"] != "Studio Org" {
					t.Fatalf("unexpected session liaison team: %v", tEntry)
				}
			}
		}
		if !foundLiaSess {
			t.Fatalf("owner overview missing session lia01")
		}

		// Shared thread carries sharing + team_id + external teammate author; private thread has sharing=nil.
		var foundSharedTh, foundPrivateTh bool
		for _, item := range win["threads"].([]any) {
			th := item.(map[string]any)
			tid := int64(th["id"].(float64))
			if tid == sharedThreadID {
				foundSharedTh = true
				sh, _ := th["sharing"].(map[string]any)
				if sh == nil || sh["visibility"] != "team" {
					t.Fatalf("shared thread missing sharing metadata: %v", th["sharing"])
				}
				tObj, _ := sh["team"].(map[string]any)
				if tObj == nil || tObj["name"] != "Game Creators" || tObj["organization"] != "Studio Org" {
					t.Fatalf("unexpected shared thread team: %v", tObj)
				}
				ext, _ := th["external"].([]any)
				if len(ext) != 1 || ext[0].(map[string]any)["owner"] != "Design Partner" {
					t.Fatalf("expected teammate in owner's external list, got %v", ext)
				}
			}
			if tid == privateThreadID {
				foundPrivateTh = true
				if th["sharing"] != nil {
					t.Fatalf("private thread must have sharing=nil, got %v", th["sharing"])
				}
			}
		}
		if !foundSharedTh || !foundPrivateTh {
			t.Fatalf("owner missing threads: shared=%v private=%v", foundSharedTh, foundPrivateTh)
		}

		// Sharing summary includes organization, team members (with has_machine flags), lent agents, and shared threads.
		sharing := body["sharing"].(map[string]any)
		if sharing["active"] != true {
			t.Fatalf("expected sharing.active=true, got %v", sharing["active"])
		}
		orgs := body["organizations"].([]any)
		if len(orgs) != 1 || orgs[0].(map[string]any)["name"] != "Studio Org" {
			t.Fatalf("unexpected organizations: %v", orgs)
		}
		teams := body["teams"].([]any)
		if len(teams) != 1 {
			t.Fatalf("expected 1 non-default team, got %v", teams)
		}
		tm0 := teams[0].(map[string]any)
		if tm0["name"] != "Game Creators" {
			t.Fatalf("unexpected team: %v", tm0)
		}
		if members := tm0["members"].([]any); len(members) < 2 {
			t.Fatalf("expected team members, got %v", members)
		}
		if agents := tm0["agents"].([]any); len(agents) != 1 {
			t.Fatalf("expected 1 lent agent in team, got %v", agents)
		}
	})

	// 3. Teammate without machine sees shared team, members, shared thread, and opaque lent agent — ZERO leakage!
	t.Run("TeammateWithoutMachineSeesOpaqueSharingWithZeroLeakage", func(t *testing.T) {
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, teammateHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("teammate overview status=%d body=%s", resp.StatusCode, raw)
		}

		forbidden := []string{
			"secret-workstation",
			"secret-lent-repo",
			"secret-private-repo",
			"secret-expired-repo",
			"secret-revoked-repo",
			"prv02",
			"Private Side Role",
			"prv03",
			"Vault Worker",
			"Owner Private Vault",
			"Private 1-on-1 Liaison",
			"claude-opus-4",
			"/home/secret/cwd",
			"secret-sess-key",
			"secret presence note",
			"98765",
			"expired-agent",
			"revoked-agent",
		}
		for _, bad := range forbidden {
			if strings.Contains(raw, bad) {
				t.Errorf("SECURITY LEAK: teammate overview exposed %q in response: %s", bad, raw)
			}
		}

		// Top-level liaisons: opaque lent agent visible to teammate under public fallback name (never raw folder name).
		const wantPublicLent = "agent of Studio Owner · Claude Code"
		if strings.Contains(raw, "lent-agent") {
			t.Errorf("SECURITY LEAK: teammate overview exposed raw agent name \"lent-agent\": %s", raw)
		}
		liaisons, _ := body["liaisons"].([]any)
		if len(liaisons) != 1 {
			t.Fatalf("teammate liaisons len=%d, want 1 (raw=%s)", len(liaisons), raw)
		}
		l0 := liaisons[0].(map[string]any)
		if l0["agent_name"] != wantPublicLent || l0["public_name_source"] != "fallback" || l0["owner_display_name"] != "Studio Owner" || l0["is_mine"] != false || l0["listening"] != true {
			t.Fatalf("unexpected teammate liaison: %v", l0)
		}

		// Session lia01 is visible as opaque session with liaisons populated and private fields redacted.
		win := body["window"].(map[string]any)
		sessions := win["sessions"].([]any)
		if len(sessions) != 1 {
			t.Fatalf("teammate sessions len=%d, want 1 (only lia01): %v", len(sessions), sessions)
		}
		s0 := sessions[0].(map[string]any)
		if s0["code"] != "lia01" || s0["agent_handle"] != wantPublicLent || s0["agent_name"] != wantPublicLent || s0["public_name_source"] != "fallback" || s0["repo"] != "" || s0["model"] != nil || s0["metrics"] != nil || s0["presence_note"] != nil {
			t.Fatalf("teammate session not properly redacted: %v", s0)
		}
		if sl, _ := s0["liaisons"].([]any); len(sl) != 1 {
			t.Fatalf("teammate lia01 missing session.liaisons: %v", s0["liaisons"])
		}

		// Shared thread visible with sharing + external lent agent; 1-on-1 and personal threads excluded.
		threads := win["threads"].([]any)
		if len(threads) != 1 {
			t.Fatalf("teammate threads len=%d, want 1 (only Shared Design Thread): %v", len(threads), threads)
		}
		th0 := threads[0].(map[string]any)
		if int64(th0["id"].(float64)) != sharedThreadID {
			t.Fatalf("unexpected thread id=%v, want %d", th0["id"], sharedThreadID)
		}
		if sh, _ := th0["sharing"].(map[string]any); sh == nil || sh["visibility"] != "team" {
			t.Fatalf("teammate shared thread missing sharing: %v", th0["sharing"])
		}
		ext, _ := th0["external"].([]any)
		if len(ext) != 1 || ext[0].(map[string]any)["name"] != wantPublicLent || ext[0].(map[string]any)["owner"] != "Studio Owner" {
			t.Fatalf("expected masked lent agent in teammate's external list, got %v", ext)
		}

		// Sharing summary includes team, members with has_machine flags, lent agent, and shared thread.
		sharing := body["sharing"].(map[string]any)
		if sharing["active"] != true {
			t.Fatalf("expected teammate sharing.active=true, got %v", sharing)
		}
		teams := body["teams"].([]any)
		if len(teams) != 1 {
			t.Fatalf("expected 1 team for teammate, got %v", teams)
		}
		tm0 := teams[0].(map[string]any)
		var sawOwnerWithMach, sawPartnerNoMach bool
		for _, mRaw := range tm0["members"].([]any) {
			m := mRaw.(map[string]any)
			if m["display_name"] == "Studio Owner" && m["has_machine"] == true && m["is_me"] == false {
				sawOwnerWithMach = true
			}
			if m["display_name"] == "Design Partner" && m["has_machine"] == false && m["is_me"] == true {
				sawPartnerNoMach = true
			}
		}
		if !sawOwnerWithMach || !sawPartnerNoMach {
			t.Fatalf("unexpected team members for teammate: %v", tm0["members"])
		}
		if st := tm0["shared_threads"].([]any); len(st) != 1 {
			t.Fatalf("expected 1 shared_thread for teammate (excluding 1-on-1), got %v", st)
		}
	})

	// 4. Guest user sees zero team liaisons, zero team threads, zero org/team sharing metadata.
	t.Run("GuestUserExcludedFromTeamSharing", func(t *testing.T) {
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, guestHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("guest overview status=%d body=%s", resp.StatusCode, raw)
		}
		if liaisons, _ := body["liaisons"].([]any); len(liaisons) != 0 {
			t.Fatalf("guest leaked liaisons: %v", liaisons)
		}
		if teams, _ := body["teams"].([]any); len(teams) != 0 {
			t.Fatalf("guest leaked teams: %v", teams)
		}
		win := body["window"].(map[string]any)
		if sessions, _ := win["sessions"].([]any); len(sessions) != 0 {
			t.Fatalf("guest leaked sessions: %v", sessions)
		}
		if threads, _ := win["threads"].([]any); len(threads) != 0 {
			t.Fatalf("guest leaked threads: %v", threads)
		}
	})
}
