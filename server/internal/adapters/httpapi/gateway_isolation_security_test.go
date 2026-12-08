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

func TestAuditGatewayIsolationIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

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
		t.Fatalf("secret keys: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Logger:        logger,
		Clock:         clk,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
	})

	doJSON := func(method, target string, payload any, headers map[string]string) (int, map[string]any, string) {
		t.Helper()
		var bodyReader io.Reader
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			bodyReader = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, target, bodyReader)
		req.RemoteAddr = "127.0.0.1:1234"
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		rawBody := rec.Body.String()
		var parsed map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
		return rec.Code, parsed, rawBody
	}

	// Seed two users: adminUser (platform_admin=true) and memberUser (platform_admin=false).
	var adminUserID, memberUserID, orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('admin-owner', 'Admin Owner', 'admin-owner@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&adminUserID); err != nil {
		t.Fatalf("seed admin user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('team-owner', 'Team Owner', 'team-owner@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&memberUserID); err != nil {
		t.Fatalf("seed member user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Org Isolation', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'admin', $3), ($1, $4, 'member', $3)
	`, orgID, adminUserID, now, memberUserID); err != nil {
		t.Fatalf("seed memberships: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, created_at) VALUES ($1, 'Private Team', $2) RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	// Only memberUser belongs to Private Team (adminUser is NOT a member).
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3)
	`, teamID, memberUserID, now); err != nil {
		t.Fatalf("seed team_members: %v", err)
	}

	adminUITok := "tok-audit-admin-ui"
	memberUITok := "tok-audit-member-ui"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4), ($5, $6, $3, $4)
	`, app.SHA256Hex(adminUITok), adminUserID, now, now.Add(24*time.Hour),
		app.SHA256Hex(memberUITok), memberUserID); err != nil {
		t.Fatalf("seed ui sessions: %v", err)
	}
	adminUIHdr := map[string]string{
		"Cookie":            "agora_interface=" + adminUITok,
		"X-Agora-Interface": "1",
	}
	memberUIHdr := map[string]string{
		"Cookie":            "agora_interface=" + memberUITok,
		"X-Agora-Interface": "1",
	}

	// Seed machine + token + agent + active session for memberUser.
	memberMachineTok := "tok-audit-member-machine"
	var memberMachineID, memberAgentID, memberSessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'member-host', 'machine', FALSE, FALSE, $2) RETURNING id
	`, memberUserID, now).Scan(&memberMachineID); err != nil {
		t.Fatalf("seed member machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap')
	`, memberMachineID, app.SHA256Hex(memberMachineTok), now); err != nil {
		t.Fatalf("seed member machine token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, measured_at)
		VALUES ($1, 'codex', $2)
	`, memberMachineID, now); err != nil {
		t.Fatalf("seed installation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'codex', 'worker', 'agora', $2, $2) RETURNING id
	`, memberMachineID, now).Scan(&memberAgentID); err != nil {
		t.Fatalf("seed member agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'wrk01', 'Worker', 'cli', 'poll', $2, $2) RETURNING id
	`, memberAgentID, now).Scan(&memberSessionID); err != nil {
		t.Fatalf("seed member session: %v", err)
	}
	// Seed a handoff row to exercise h.trigger_kind in /api/v3/ui/sessions.
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, requester_name, owner_user_id, trigger_kind, reason, requested_at, due_at)
		VALUES ($1, $2, 'handoff_note', 'operator', 'team-owner@agora', 'Team Owner', $3, 'manual', 'check sessions query', $4, $5)
	`, memberSessionID, memberAgentID, memberUserID, now, now.Add(15*time.Minute)); err != nil {
		t.Fatalf("seed handoff: %v", err)
	}

	memberAgentHdr := map[string]string{
		"X-Agora-Token":   memberMachineTok,
		"X-Agora-Session": "wrk01",
	}

	// Create a team thread owned by memberUser's team.
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, access, team_id, created_by, created_at, last_activity_at)
		VALUES ('Gateway Isolation Thread', 'open', 'team', 'free', $1, $2, $3, $3) RETURNING id
	`, teamID, memberAgentID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5)
	`, memberAgentID, teamID, memberUserID, now, memberSessionID); err != nil {
		t.Fatalf("seed team availability: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0)
	`, threadID, memberAgentID, memberSessionID, now); err != nil {
		t.Fatalf("seed participant: %v", err)
	}

	// 1. Pre-history document created BEFORE the gateway (include_history=false).
	code, preDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), map[string]any{
		"title":    "Pre-History Spec",
		"content":  "Secret content written before gateway creation.",
		"audience": "human",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("create pre-history doc: status=%d body=%s", code, raw)
	}
	preDocID := int64(preDocBody["id"].(float64))

	// Advance clock so gateway creation timestamp is strictly after pre-history doc.
	clk.Advance(2 * time.Minute)

	// Create a gateway WITHOUT history (history=false).
	code, gwBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadID), map[string]any{
		"name":    "External Guest",
		"history": false,
	}, memberUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("create gateway: status=%d body=%s", code, raw)
	}
	gwCode := gwBody["code"].(string)

	// Activate gateway to get guest token.
	code, actBody, raw := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{
		"code": gwCode,
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("activate gateway: status=%d body=%s", code, raw)
	}
	gwHdr := map[string]string{"X-Agora-Passerelle": actBody["token"].(string)}

	// Advance clock for post-gateway messages and documents.
	clk.Advance(1 * time.Minute)

	// 2. Post a visible message and an archived/hidden message after gateway creation.
	code, visMsgBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Visible post-gateway message",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("post visible message: status=%d body=%s", code, raw)
	}
	_ = visMsgBody

	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Hidden archived message must never leak",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("post hidden message: status=%d body=%s", code, raw)
	}
	tag, err := pool.Exec(ctx, `
		UPDATE messages SET archived_at = $1
		WHERE thread_id = $2 AND content = 'Hidden archived message must never leak'
	`, clk.Now().UTC(), threadID)
	if err != nil {
		t.Fatalf("archive message: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("expected 1 archived message row, got %d", tag.RowsAffected())
	}

	// 3. Create post-gateway documents:
	//    (a) audience='agents' (must be hidden from guests)
	//    (b) backing deck in state='draft' (must be hidden from guests)
	//    (c) audience='human' and state='ready' (must be visible to guests)
	code, agentsDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), map[string]any{
		"title":    "Internal Agents Notes",
		"content":  "Internal coordination only.",
		"audience": "agents",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("create agents-only doc: status=%d body=%s", code, raw)
	}
	agentsDocID := int64(agentsDocBody["id"].(float64))

	code, draftDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), map[string]any{
		"title":    "Draft Backing Deck Doc",
		"content":  "Work in progress draft content.",
		"audience": "human",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("create draft doc: status=%d body=%s", code, raw)
	}
	draftDocID := int64(draftDocBody["id"].(float64))
	if _, err := pool.Exec(ctx, `
		UPDATE decks SET state = 'draft'
		WHERE id = (SELECT deck_id FROM documents WHERE id = $1)
	`, draftDocID); err != nil {
		t.Fatalf("mark backing deck draft: %v", err)
	}

	code, visibleDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), map[string]any{
		"title":    "Published Guest Doc",
		"content":  "Safe content for the external guest.",
		"audience": "human",
	}, memberAgentHdr)
	if code != http.StatusCreated {
		t.Fatalf("create visible doc: status=%d body=%s", code, raw)
	}
	visibleDocID := int64(visibleDocBody["id"].(float64))

	t.Run("GatewayExcludesHiddenMessagesAndRestrictedDocuments", func(t *testing.T) {
		code, viewBody, raw := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
		if code != http.StatusOK {
			t.Fatalf("GET /api/v3/gateway/thread: status=%d body=%s", code, raw)
		}

		// Verify messages: visible message is present, archived/hidden message is absent.
		foundVisibleMsg := false
		for _, item := range viewBody["messages"].([]any) {
			m := item.(map[string]any)
			content, _ := m["content"].(string)
			if content == "Hidden archived message must never leak" {
				t.Fatalf("archived/hidden message leaked to guest gateway: %v", m)
			}
			if content == "Visible post-gateway message" {
				foundVisibleMsg = true
			}
		}
		if !foundVisibleMsg {
			t.Fatalf("expected visible post-gateway message in guest view, got: %v", viewBody["messages"])
		}

		// Verify documents list: only visibleDocID is present.
		foundVisibleDoc := false
		for _, item := range viewBody["documents"].([]any) {
			d := item.(map[string]any)
			id := int64(d["id"].(float64))
			switch id {
			case preDocID:
				t.Fatalf("pre-history document %d leaked into guest listing", preDocID)
			case agentsDocID:
				t.Fatalf("audience=agents document %d leaked into guest listing", agentsDocID)
			case draftDocID:
				t.Fatalf("draft document %d leaked into guest listing", draftDocID)
			case visibleDocID:
				foundVisibleDoc = true
			}
		}
		if !foundVisibleDoc {
			t.Fatalf("expected visible document %d in guest listing, got: %v", visibleDocID, viewBody["documents"])
		}

		// Verify direct read GET /api/v3/gateway/documents/{id} enforces the same rules.
		for _, tc := range []struct {
			name string
			id   int64
		}{
			{name: "pre-history", id: preDocID},
			{name: "audience-agents", id: agentsDocID},
			{name: "draft-deck", id: draftDocID},
		} {
			code, _, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/gateway/documents/%d", tc.id), nil, gwHdr)
			if code != http.StatusNotFound {
				t.Fatalf("direct gateway read of %s doc %d: status=%d body=%s, want 404", tc.name, tc.id, code, raw)
			}
		}

		code, docResp, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/gateway/documents/%d", visibleDocID), nil, gwHdr)
		if code != http.StatusOK {
			t.Fatalf("direct gateway read of visible doc %d: status=%d body=%s, want 200", visibleDocID, code, raw)
		}
		if int64(docResp["id"].(float64)) != visibleDocID {
			t.Fatalf("unexpected visible doc id: %v", docResp["id"])
		}
	})

	t.Run("UIListSessionsUsesTriggerKind", func(t *testing.T) {
		code, sessBody, raw := doJSON(http.MethodGet, "/api/v3/ui/sessions", nil, memberUIHdr)
		if code != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/sessions: status=%d body=%s", code, raw)
		}
		sessions, ok := sessBody["sessions"].([]any)
		if !ok || len(sessions) == 0 {
			t.Fatalf("expected at least 1 session with handoff trigger_kind, got: %s", raw)
		}
		first := sessions[0].(map[string]any)
		handoff, _ := first["handoff"].(map[string]any)
		if handoff == nil || handoff["trigger"] != "manual" {
			t.Fatalf("expected handoff.trigger=manual, got: %v", first["handoff"])
		}
	})

	t.Run("PlatformAdminHasNoCrossTeamSecretOrCrossAccountBrowseBypass", func(t *testing.T) {
		// PlatformAdmin who is not a member of Private Team must be refused on human secrets.
		code, _, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadID), nil, adminUIHdr)
		if code != http.StatusForbidden {
			t.Fatalf("cross-team platform_admin human secrets list: status=%d body=%s, want 403", code, raw)
		}

		// PlatformAdmin must not browse another user's machine.
		code, _, raw = doJSON(http.MethodPost, "/api/v3/ui/machines/browse", map[string]any{
			"machine": "member-host",
			"tool":    "codex",
		}, adminUIHdr)
		if code != http.StatusNotFound {
			t.Fatalf("cross-account platform_admin machine browse: status=%d body=%s, want 404", code, raw)
		}
	})
}
