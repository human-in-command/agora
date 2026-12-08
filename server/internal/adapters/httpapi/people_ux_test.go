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
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestInvitationWithoutEmailFlow(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC))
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

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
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
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		rawResp, _ := io.ReadAll(resp.Body)
		if len(rawResp) > 0 {
			_ = json.Unmarshal(rawResp, &out)
		}
		return resp, out
	}

	ctx := context.Background()
	now := clk.Now()

	// Seed owner user, organization, default team, and a custom team.
	var ownerID, orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('owner', 'Workspace Owner', 'owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, state, created_at)
		VALUES ('Shared Studio', 'active', $1)
		RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'owner', $3)
	`, orgID, ownerID, now); err != nil {
		t.Fatalf("insert membership: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Général', TRUE, $2)
	`, orgID, now); err != nil {
		t.Fatalf("insert default team: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Design', FALSE, $2)
		RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("insert custom team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $3)
	`, teamID, ownerID, now); err != nil {
		t.Fatalf("add owner to team: %v", err)
	}

	ownerToken := "owner-session-token-link-invite"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(ownerToken), ownerID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert owner ui session: %v", err)
	}
	ownerHeaders := map[string]string{
		"Cookie":            "agora_interface=" + ownerToken,
		"X-Agora-Interface": "1",
	}

	// 1. Creating an invitation with an invalid email still returns 422.
	resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member", "team_id": teamID, "email": "not-an-email"}, ownerHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for malformed email, got %d %v", resp.StatusCode, body)
	}

	// 2. Creating an invitation with NO email succeeds and returns email=null.
	resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member", "team_id": teamID, "label": "Design"}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create email-less invitation: got %d %v", resp.StatusCode, body)
	}
	if body["email"] != nil {
		t.Fatalf("expected email=nil on link-only invitation, got %v", body["email"])
	}
	invCode, _ := body["code"].(string)
	if invCode == "" {
		t.Fatalf("expected invitation code, got %v", body)
	}

	// 3. Preview works cleanly for a link-only invitation.
	resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/preview",
		map[string]any{"code": invCode}, map[string]string{"X-Agora-Interface": "1"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview email-less invitation: got %d %v", resp.StatusCode, body)
	}
	if body["organization"] != "Shared Studio" || body["role"] != "member" || body["email"] != nil {
		t.Fatalf("unexpected preview payload: %v", body)
	}

	// 4. Accepting the link-only invitation with display_name + personal_code (no email) creates User 2 in the team.
	resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/accept",
		map[string]any{"code": invCode, "display_name": "Partner Guest", "personal_code": "shared-secret-99"},
		map[string]string{"X-Agora-Interface": "1"})
	if resp.StatusCode != http.StatusOK || body["new_user"] != true || body["authenticated"] != true {
		t.Fatalf("accept email-less invitation: got %d %v", resp.StatusCode, body)
	}
	userObj, ok := body["user"].(map[string]any)
	if !ok {
		t.Fatalf("missing user object: %v", body)
	}
	user2ID := int64(userObj["id"].(float64))
	user2Login := userObj["login"].(string)
	if user2Login != "partner-guest" {
		t.Fatalf("expected derived login 'partner-guest', got %q", user2Login)
	}
	if userObj["display_name"] != "Partner Guest" {
		t.Fatalf("expected display_name 'Partner Guest', got %v", userObj["display_name"])
	}

	var inTeam bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)
	`, teamID, user2ID).Scan(&inTeam); err != nil {
		t.Fatalf("check team membership: %v", err)
	}
	if !inTeam {
		t.Fatalf("expected new user %d to be a member of team %d", user2ID, teamID)
	}

	// 5. Creating a second link-only invitation (explicit email: null) and accepting with an optional email also works.
	resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member", "team_id": teamID, "email": nil}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second email-less invitation: got %d %v", resp.StatusCode, body)
	}
	invCode2 := body["code"].(string)
	resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/accept",
		map[string]any{
			"code":          invCode2,
			"display_name":  "Third Member",
			"email":         "Third@Example.Test",
			"personal_code": "another-secret-99",
		},
		map[string]string{"X-Agora-Interface": "1"})
	if resp.StatusCode != http.StatusOK || body["new_user"] != true {
		t.Fatalf("accept with optional email: got %d %v", resp.StatusCode, body)
	}
	user3Obj := body["user"].(map[string]any)
	if user3Obj["email"] != "third@example.test" {
		t.Fatalf("expected normalized email 'third@example.test', got %v", user3Obj["email"])
	}
}

func TestTeamExplicitInvitationAndSafeDeletion(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC))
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

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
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
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp, out
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// Seed owner, organization, a legacy default "General" team, and a dedicated "Design" team.
	var ownerID, orgID, generalTeamID, designTeamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('owner', 'Owner One', 'owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, state, created_at)
		VALUES ('Acme Studio', 'active', $1)
		RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'owner', $3)
	`, orgID, ownerID, now); err != nil {
		t.Fatalf("insert owner membership: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'General', TRUE, $2)
		RETURNING id
	`, orgID, now).Scan(&generalTeamID); err != nil {
		t.Fatalf("insert default team: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Design', FALSE, $2)
		RETURNING id
	`, orgID, now).Scan(&designTeamID); err != nil {
		t.Fatalf("insert design team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $3, $4), ($2, $3, $4)
	`, generalTeamID, designTeamID, ownerID, now); err != nil {
		t.Fatalf("insert owner team memberships: %v", err)
	}

	ownerToken := "owner-session-token-explicit-team-01"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(ownerToken), ownerID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert owner session: %v", err)
	}
	ownerHeaders := map[string]string{
		"Cookie":            "agora_interface=" + ownerToken,
		"X-Agora-Interface": "1",
	}

	// 1. Invite a new member explicitly into the Design team.
	resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member", "team_id": designTeamID, "label": "Designer"}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create design invitation: got %d %v", resp.StatusCode, body)
	}
	invCode := body["code"].(string)

	// Accept invitation as a new member.
	resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/accept",
		map[string]any{"code": invCode, "display_name": "Design Member", "personal_code": "design-passphrase-99"},
		map[string]string{"X-Agora-Interface": "1"})
	if resp.StatusCode != http.StatusOK || body["new_user"] != true {
		t.Fatalf("accept design invitation: got %d %v", resp.StatusCode, body)
	}
	memberID := int64(body["user"].(map[string]any)["id"].(float64))
	var memberCookie string
	for _, c := range resp.Cookies() {
		if c.Name == "agora_interface" && c.Value != "" {
			memberCookie = c.Value
		}
	}
	if memberCookie == "" {
		t.Fatalf("expected session cookie for invited member")
	}
	memberHeaders := map[string]string{
		"Cookie":            "agora_interface=" + memberCookie,
		"X-Agora-Interface": "1",
	}

	// Member must be in Design ONLY, never silently added to General (is_default = TRUE).
	var inDesign, inGeneral bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)`, designTeamID, memberID).Scan(&inDesign); err != nil {
		t.Fatalf("check design membership: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)`, generalTeamID, memberID).Scan(&inGeneral); err != nil {
		t.Fatalf("check general membership: %v", err)
	}
	if !inDesign {
		t.Fatalf("expected invited member to be in Design team (%d)", designTeamID)
	}
	if inGeneral {
		t.Fatalf("invited member was silently added to default General team (%d)", generalTeamID)
	}

	// 2. Seed one thread in Design so Design is non-empty, while a newly created Empty team has 0 threads.
	var ownerMachID, ownerAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'agora', 'application', FALSE, TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&ownerMachID); err != nil {
		t.Fatalf("insert owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'owner', '', $2, $3, $3)
		RETURNING id
	`, ownerMachID, ownerID, now).Scan(&ownerAgentID); err != nil {
		t.Fatalf("insert owner agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO threads (subject, state, scope, access, team_id, created_by, created_at, last_activity_at)
		VALUES ('Design Kickoff', 'open', 'team', 'invitation', $1, $2, $3, $3)
	`, designTeamID, ownerAgentID, now); err != nil {
		t.Fatalf("insert team thread: %v", err)
	}
	resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/teams", orgID),
		map[string]any{"name": "Empty Squad"}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create empty team: got %d %v", resp.StatusCode, body)
	}
	emptyTeamID := int64(body["id"].(float64))

	// Create a pending invitation targeting Empty Squad to verify safe cleanup on deletion.
	resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member", "team_id": emptyTeamID, "label": "Pending Squad"}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create empty team invitation: got %d %v", resp.StatusCode, body)
	}

	// Verify GET /api/v3/ui/people reports accurate thread_count on each team.
	resp, body = doJSON(http.MethodGet, "/api/v3/ui/people", nil, ownerHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get people: got %d %v", resp.StatusCode, body)
	}
	orgsList := body["organizations"].([]any)
	teamsList := orgsList[0].(map[string]any)["teams"].([]any)
	countsByID := map[int64]int64{}
	for _, raw := range teamsList {
		tm := raw.(map[string]any)
		countsByID[int64(tm["id"].(float64))] = int64(tm["thread_count"].(float64))
	}
	if countsByID[designTeamID] != 1 {
		t.Fatalf("expected design team thread_count=1, got %d", countsByID[designTeamID])
	}
	if countsByID[emptyTeamID] != 0 {
		t.Fatalf("expected empty team thread_count=0, got %d", countsByID[emptyTeamID])
	}

	// 3. Regular member cannot delete a team -> 403.
	resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/teams/%d", emptyTeamID), nil, memberHeaders)
	if resp.StatusCode != http.StatusForbidden || body["error"] != "not_organization_admin" {
		t.Fatalf("expected 403 not_organization_admin for member delete, got %d %v", resp.StatusCode, body)
	}

	// 4. Deleting a non-empty team returns 409 team_not_empty.
	resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/teams/%d", designTeamID), nil, ownerHeaders)
	if resp.StatusCode != http.StatusConflict || body["error"] != "team_not_empty" {
		t.Fatalf("expected 409 team_not_empty for non-empty team, got %d %v", resp.StatusCode, body)
	}

	// 5. Deleting an empty team succeeds -> 200 and team row is removed.
	resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/teams/%d", emptyTeamID), nil, ownerHeaders)
	if resp.StatusCode != http.StatusOK || body["deleted"] != true {
		t.Fatalf("expected 200 deleted=true for empty team, got %d %v", resp.StatusCode, body)
	}
	var stillExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teams WHERE id = $1)`, emptyTeamID).Scan(&stillExists); err != nil {
		t.Fatalf("check deleted team: %v", err)
	}
	if stillExists {
		t.Fatalf("expected empty team %d to be deleted from database", emptyTeamID)
	}
}
