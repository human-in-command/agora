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

func TestOpusAuditO6UIParityIntegration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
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
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		_ = json.Unmarshal(rawResp, &parsed)
		return resp, parsed
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// Seed platform admin (owner-one) and a regular user (member-one).
	var ownerID, memberID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('owner-one', 'Owner One', 'owner-one@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner-one: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('member-one', 'Member One', 'member-one@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&memberID); err != nil {
		t.Fatalf("seed member-one: %v", err)
	}

	ownerTok := "owner-ui-session-token-o6"
	memberTok := "member-ui-session-token-o6"
	for _, u := range []struct {
		id  int64
		tok string
	}{{ownerID, ownerTok}, {memberID, memberTok}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(u.tok), u.id, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session: %v", err)
		}
	}
	ownerHeaders := map[string]string{
		"Cookie":            "agora_interface=" + ownerTok,
		"X-Agora-Interface": "1",
	}
	memberHeaders := map[string]string{
		"Cookie":            "agora_interface=" + memberTok,
		"X-Agora-Interface": "1",
	}

	// Seed machine, human agent, worker agent, open session, and a thread for erase tests.
	var machineID, humanAgentID, workerAgentID, workerSessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('host-one', $1, 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id, created_at)
		VALUES ('owner-one', $1, 'human', '', $2, $3)
		RETURNING id
	`, machineID, ownerID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, created_at)
		VALUES ('worker-alpha', $1, 'codex', 'repo-alpha', $2)
		RETURNING id
	`, machineID, now).Scan(&workerAgentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (code, agent_id, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ('ses01', $1, 'Liaison Ops', 'codex', 'poll', $2, $2)
		RETURNING id
	`, workerAgentID, now).Scan(&workerSessionID); err != nil {
		t.Fatalf("seed worker session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, owner_user_id, created_by, state, created_at)
		VALUES ('Erase Test Thread', 'personal', $1, $2, 'open', $3)
		RETURNING id
	`, ownerID, humanAgentID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at)
		VALUES ($1, $2, 'creator', $3), ($1, $4, 'member', $3)
	`, threadID, humanAgentID, now, workerAgentID); err != nil {
		t.Fatalf("seed participants: %v", err)
	}

	// =========================================================================
	// 1. UI Erase & Delete for Document, Attachment, and Message
	// =========================================================================
	t.Run("UIEraseDocumentAttachmentMessage", func(t *testing.T) {
		// Seed a document, an attachment (+ object store blob + carrier message), and an authored + system message.
		var docID, carrierMsgID, attID, authoredMsgID, sysMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO documents (thread_id, title, content, created_by, created_at)
			VALUES ($1, 'Secret Spec', 'contains leaked token', $2, $3)
			RETURNING id
		`, threadID, workerAgentID, now).Scan(&docID); err != nil {
			t.Fatalf("seed doc: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'attached secret file', $4)
			RETURNING id
		`, threadID, ownerID, workerAgentID, now).Scan(&carrierMsgID); err != nil {
			t.Fatalf("seed carrier msg: %v", err)
		}
		blobKey := "attachments/test/leaked.txt"
		if _, err := objStore.Put(ctx, blobKey, "text/plain", 11, strings.NewReader("secret-data")); err != nil {
			t.Fatalf("put blob: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO attachments (thread_id, message_id, name, content_type, size_bytes, sha256, object_key, created_by, created_at)
			VALUES ($1, $2, 'leaked.txt', 'text/plain', 11, $3, $4, $5, $6)
			RETURNING id
		`, threadID, carrierMsgID, app.SHA256Hex("secret-data"), blobKey, workerAgentID, now).Scan(&attID); err != nil {
			t.Fatalf("seed attachment: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, summary, created_at)
			VALUES ($1, $2, 'message', $3, 'leaked api key here', 'summary', $4)
			RETURNING id
		`, threadID, ownerID, workerAgentID, now).Scan(&authoredMsgID); err != nil {
			t.Fatalf("seed authored msg: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, content, event, created_at)
			VALUES ($1, $2, 'system', 'Thread opened', 'opened', $3)
			RETURNING id
		`, threadID, ownerID, now).Scan(&sysMsgID); err != nil {
			t.Fatalf("seed system msg: %v", err)
		}

		// Missing reason -> 422 reason_required.
		resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/erase", threadID, docID),
			map[string]any{"reason": "   "}, ownerHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity || body["error"] != "reason_required" {
			t.Fatalf("erase doc blank reason: got %d %v", resp.StatusCode, body)
		}

		// Non-participant cannot erase -> 404 (not visible) or 403.
		resp, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/erase", threadID, docID),
			map[string]any{"reason": "leak"}, memberHeaders)
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-participant erase doc: got %d", resp.StatusCode)
		}

		// Erase document succeeds.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/erase", threadID, docID),
			map[string]any{"reason": "credential leaked"}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["deleted"] != true || body["title"] != "Secret Spec" {
			t.Fatalf("erase doc: got %d %v", resp.StatusCode, body)
		}
		var docCount int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM documents WHERE id = $1`, docID).Scan(&docCount)
		if docCount != 0 {
			t.Fatalf("expected document row deleted, count=%d", docCount)
		}

		// Erase attachment deletes DB row, erases carrier message, and removes object store blob.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/erase", threadID, attID),
			map[string]any{"reason": "secret file"}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["deleted"] != true || body["file_removed"] != true || body["name"] != "leaked.txt" {
			t.Fatalf("erase attachment: got %d %v", resp.StatusCode, body)
		}
		if _, err := objStore.Head(ctx, blobKey); err == nil {
			t.Fatalf("expected blob %q to be removed from object store", blobKey)
		}
		var carrierContent string
		var carrierDeletedAt *time.Time
		_ = pool.QueryRow(ctx, `SELECT content, deleted_at FROM messages WHERE id = $1`, carrierMsgID).Scan(&carrierContent, &carrierDeletedAt)
		if carrierContent != "" || carrierDeletedAt == nil {
			t.Fatalf("expected carrier message erased, content=%q deleted_at=%v", carrierContent, carrierDeletedAt)
		}

		// Erase system line -> 409 system_line.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/messages/%d/erase", threadID, sysMsgID),
			map[string]any{"reason": "test"}, ownerHeaders)
		if resp.StatusCode != http.StatusConflict || body["error"] != "system_line" {
			t.Fatalf("erase system message: got %d %v", resp.StatusCode, body)
		}

		// Erase authored message succeeds and is idempotent.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/messages/%d/erase", threadID, authoredMsgID),
			map[string]any{"reason": "key leaked"}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["deleted"] != true || body["already_deleted"] != false || body["content"] != "" {
			t.Fatalf("erase message: got %d %v", resp.StatusCode, body)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/messages/%d/erase", threadID, authoredMsgID),
			map[string]any{"reason": "key leaked"}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["already_deleted"] != true {
			t.Fatalf("re-erase message: got %d %v", resp.StatusCode, body)
		}
	})

	// =========================================================================
	// 2. UI People / Organizations / Teams / Invitations + Authorization
	// =========================================================================
	var orgID, opsTeamID int64
	t.Run("UIPeopleOrganizationsTeamsInvitations", func(t *testing.T) {
		// Non-platform-admin cannot create organization -> 403.
		resp, body := doJSON(http.MethodPost, "/api/v3/ui/organizations", map[string]any{"name": "Blocked Org"}, memberHeaders)
		if resp.StatusCode != http.StatusForbidden || body["error"] != "not_platform_admin" {
			t.Fatalf("non-admin create org: got %d %v", resp.StatusCode, body)
		}

		// Platform admin creates organization.
		resp, body = doJSON(http.MethodPost, "/api/v3/ui/organizations", map[string]any{"name": "Acme Labs"}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create org: got %d %v", resp.StatusCode, body)
		}
		orgID = int64(body["id"].(float64))

		// Platform admin (not yet a member) invites first owner (without being a member).
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
			map[string]any{"role": "owner", "email": "owner-one@example.test"}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create owner invite: got %d %v", resp.StatusCode, body)
		}
		if gotCC := resp.Header.Get("Cache-Control"); !strings.Contains(gotCC, "no-store") {
			t.Fatalf("expected Cache-Control: no-store on invitation creation, got %q", gotCC)
		}
		ownerCode := body["code"].(string)

		// Owner-one accepts as current user.
		resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/accept",
			map[string]any{"code": ownerCode, "as_current_user": true}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["new_user"] != false {
			t.Fatalf("accept owner invite as current user: got %d %v", resp.StatusCode, body)
		}

		// Owner renames organization.
		resp, body = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/ui/organizations/%d", orgID),
			map[string]any{"name": "Acme Core"}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["name"] != "Acme Core" {
			t.Fatalf("rename org: got %d %v", resp.StatusCode, body)
		}

		// Owner creates team "Ops" (creator is auto-added).
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/teams", orgID),
			map[string]any{"name": "Ops"}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated || body["name"] != "Ops" {
			t.Fatalf("create team: got %d %v", resp.StatusCode, body)
		}
		opsTeamID = int64(body["id"].(float64))

		// Owner invites a brand-new user (invitee-one) as member into Ops.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
			map[string]any{"role": "member", "team_id": opsTeamID, "label": "Ops joiner", "email": "invitee.one@example.test"}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create member invite: got %d %v", resp.StatusCode, body)
		}
		invCode := body["code"].(string)

		// Preview without X-Agora-Interface header -> 403.
		resp, _ = doJSON(http.MethodPost, "/api/v3/ui/invitations/preview", map[string]any{"code": invCode}, nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("preview without header: got %d", resp.StatusCode)
		}

		// Preview with header (no session cookie) succeeds.
		resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/preview",
			map[string]any{"code": invCode}, map[string]string{"X-Agora-Interface": "1"})
		if resp.StatusCode != http.StatusOK || body["organization"] != "Acme Core" || body["email"] != "invitee.one@example.test" {
			t.Fatalf("preview invitation: got %d %v", resp.StatusCode, body)
		}

		// Accept invitation as new user creates account and sets session cookie.
		resp, body = doJSON(http.MethodPost, "/api/v3/ui/invitations/accept",
			map[string]any{"code": invCode, "display_name": "Invitee One", "personal_code": "correct-horse-99"},
			map[string]string{"X-Agora-Interface": "1"})
		if resp.StatusCode != http.StatusOK || body["new_user"] != true || body["authenticated"] != true {
			t.Fatalf("accept invitation new user: got %d %v", resp.StatusCode, body)
		}
		userObj := body["user"].(map[string]any)
		inviteeLogin := userObj["login"].(string)
		var inviteeCookie string
		for _, c := range resp.Cookies() {
			if c.Name == "agora_interface" && c.Value != "" {
				inviteeCookie = c.Value
			}
		}
		if inviteeCookie == "" {
			t.Fatalf("expected agora_interface cookie on new user accept")
		}
		inviteeHeaders := map[string]string{
			"Cookie":            "agora_interface=" + inviteeCookie,
			"X-Agora-Interface": "1",
		}

		// Regular member cannot create a team -> 403.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/teams", orgID),
			map[string]any{"name": "Forbidden Team"}, inviteeHeaders)
		if resp.StatusCode != http.StatusForbidden || body["error"] != "not_organization_admin" {
			t.Fatalf("member create team: got %d %v", resp.StatusCode, body)
		}

		// Revoke a second pending invitation.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
			map[string]any{"role": "member", "email": "temp@example.test"}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create second invite: got %d %v", resp.StatusCode, body)
		}
		secondInvID := int64(body["id"].(float64))
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations/%d/revoke", orgID, secondInvID),
			map[string]any{}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["revoked_at"] == nil {
			t.Fatalf("revoke invite: got %d %v", resp.StatusCode, body)
		}

		// Remove and re-add invitee to Ops team.
		resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/teams/%d/members/%s", opsTeamID, inviteeLogin), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["login"] != inviteeLogin {
			t.Fatalf("remove team member: got %d %v", resp.StatusCode, body)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/teams/%d/members", opsTeamID),
			map[string]any{"login": inviteeLogin}, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["login"] != inviteeLogin {
			t.Fatalf("add team member: got %d %v", resp.StatusCode, body)
		}

		// Disable and re-enable invitee account.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/accounts/%s/disable", orgID, inviteeLogin), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["state"] != "suspended" {
			t.Fatalf("disable account: got %d %v", resp.StatusCode, body)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/accounts/%s/enable", orgID, inviteeLogin), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["state"] != "active" {
			t.Fatalf("enable account: got %d %v", resp.StatusCode, body)
		}

		// Last owner cannot leave -> 409 last_owner.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/leave", orgID), nil, ownerHeaders)
		if resp.StatusCode != http.StatusConflict || body["error"] != "last_owner" {
			t.Fatalf("last owner leave: got %d %v", resp.StatusCode, body)
		}

		// Owner removes invitee from organization.
		resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/organizations/%d/members/%s", orgID, inviteeLogin), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["login"] != inviteeLogin {
			t.Fatalf("remove org member: got %d %v", resp.StatusCode, body)
		}
	})

	// =========================================================================
	// 3. UI Availabilities (structured shape, CRUD, activity, team agents)
	// =========================================================================
	t.Run("UIAvailabilitiesAndTeamAgents", func(t *testing.T) {
		future := now.Add(48 * time.Hour).Format(time.RFC3339)

		// Create availability with designated open session.
		resp, body := doJSON(http.MethodPost, "/api/v3/ui/availabilities", map[string]any{
			"agent":      "worker-alpha@host-one",
			"team_id":    opsTeamID,
			"direction":  "listen",
			"expires_at": future,
			"liaison":    "designate",
			"session":    "ses01",
		}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create availability: got %d %v", resp.StatusCode, body)
		}
		avObj := body["availability"].(map[string]any)
		avID := int64(avObj["id"].(float64))

		// Verify GET /api/v3/ui/availabilities returns structured nested agent/team/liaison objects.
		resp, body = doJSON(http.MethodGet, "/api/v3/ui/availabilities", nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list availabilities: got %d %v", resp.StatusCode, body)
		}
		items := body["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("expected 1 availability, got %d", len(items))
		}
		item := items[0].(map[string]any)
		agentMap, ok := item["agent"].(map[string]any)
		if !ok || agentMap["name"] != "worker-alpha" || agentMap["machine"] != "host-one" {
			t.Fatalf("expected structured agent object, got %#v", item["agent"])
		}
		teamMap, ok := item["team"].(map[string]any)
		if !ok || teamMap["name"] != "Ops" || teamMap["organization"] != "Acme Core" {
			t.Fatalf("expected structured team object, got %#v", item["team"])
		}
		liaisonMap, ok := item["liaison"].(map[string]any)
		if !ok || liaisonMap["code"] != "ses01" || liaisonMap["open"] != true {
			t.Fatalf("expected structured liaison object, got %#v", item["liaison"])
		}
		if item["active"] != true {
			t.Fatalf("expected active=true, got %#v", item["active"])
		}

		// PATCH availability: change direction to both and clear expires_at with null.
		resp, body = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/ui/availabilities/%d", avID), map[string]any{
			"direction":  "both",
			"expires_at": nil,
		}, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("patch availability: got %d %v", resp.StatusCode, body)
		}
		patched := body["availability"].(map[string]any)
		if patched["direction"] != "both" || patched["expires_at"] != nil {
			t.Fatalf("unexpected patched availability: %#v", patched)
		}

		// GET /api/v3/ui/teams/{team_id}/agents returns agent without machine/repo.
		resp, body = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", opsTeamID), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("team agents: got %d %v", resp.StatusCode, body)
		}
		tAgents := body["items"].([]any)
		if len(tAgents) != 1 {
			t.Fatalf("expected 1 team agent, got %d", len(tAgents))
		}
		ta := tAgents[0].(map[string]any)
		if ta["name"] != "worker-alpha" || ta["listening"] != true || ta["opening"] != true {
			t.Fatalf("unexpected team agent: %#v", ta)
		}
		if _, leaked := ta["machine"]; leaked {
			t.Fatalf("team agent must not leak machine")
		}

		// Non-member cannot read team agents -> 404.
		resp, _ = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", opsTeamID), nil, memberHeaders)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("non-member team agents: got %d", resp.StatusCode)
		}

		// Seed a team announcement authored by worker-alpha and check /activity.
		var teamThreadID, annMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, scope, team_id, created_by, state, created_at)
			VALUES ('Ops Announcement Thread', 'team', $1, $2, 'open', $3)
			RETURNING id
		`, opsTeamID, humanAgentID, now).Scan(&teamThreadID); err != nil {
			t.Fatalf("seed team thread: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, team_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'Need help with deployment', $4)
			RETURNING id
		`, teamThreadID, opsTeamID, workerAgentID, now).Scan(&annMsgID); err != nil {
			t.Fatalf("seed announcement msg: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO announcements (message_id, team_id, created_at)
			VALUES ($1, $2, $3)
		`, annMsgID, opsTeamID, now); err != nil {
			t.Fatalf("seed announcement: %v", err)
		}

		resp, body = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/availabilities/%d/activity", avID), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("availability activity: got %d %v", resp.StatusCode, body)
		}
		actItems := body["items"].([]any)
		if len(actItems) != 1 {
			t.Fatalf("expected 1 activity item, got %d", len(actItems))
		}
		act0 := actItems[0].(map[string]any)
		if act0["role"] != "announcer" || act0["state"] != "open" || act0["excerpt"] != "Need help with deployment" {
			t.Fatalf("unexpected activity item: %#v", act0)
		}

		// DELETE availability returns stop_liaison for open liaison session.
		resp, body = doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/availabilities/%d", avID), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || body["revoked_at"] == nil {
			t.Fatalf("delete availability: got %d %v", resp.StatusCode, body)
		}
		stopLiaison, ok := body["stop_liaison"].(map[string]any)
		if !ok || int64(stopLiaison["session_id"].(float64)) != workerSessionID {
			t.Fatalf("expected stop_liaison for session %d, got %#v", workerSessionID, body["stop_liaison"])
		}
	})
}
