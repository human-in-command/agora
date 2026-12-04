package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func newP2BTestEnv(t *testing.T) (*httptest.Server, *ports.FakeClock, func(string, string, any, map[string]string) (*http.Response, map[string]any), *postgres.AuthRepo, *app.AuthService, *postgres.EphemeralStore, *httpapi.Dependencies) {
	t.Helper()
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

	deps := &httpapi.Dependencies{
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
	}
	router := httpapi.NewRouter(*deps)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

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

	return srv, clk, doJSON, authRepo, authSvc, ephemeral, deps
}

func TestPublicLoginLockoutDoesNotBlockLAN(t *testing.T) {
	_, _, doJSON, _, _, _, _ := newP2BTestEnv(t)

	// Bootstrap initial platform admin with a personal code.
	setupResp, setupBody := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":         "owner-lan",
		"email":         "owner-lan@example.test",
		"display_name":  "Owner LAN",
		"personal_code": "secret-pass-2026",
	}, map[string]string{
		"X-Agora-Interface": "1",
	})
	if setupResp.StatusCode != http.StatusCreated && setupResp.StatusCode != http.StatusOK {
		t.Fatalf("setup failed: status=%d body=%v", setupResp.StatusCode, setupBody)
	}

	// Send 5 failed login attempts from a public IP.
	publicHeaders := map[string]string{
		"X-Agora-Interface": "1",
		"X-Forwarded-For":   "203.0.113.42",
	}
	for i := 1; i <= 4; i++ {
		resp, body := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "owner-lan",
			"code":  "wrong-code-1234",
		}, publicHeaders)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d body=%v", i, resp.StatusCode, body)
		}
	}

	// 5th failed attempt locks that public IP and returns 429 with retry_after_s > 0.
	resp5, body5 := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
		"login": "owner-lan",
		"code":  "wrong-code-1234",
	}, publicHeaders)
	if resp5.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("attempt 5: expected 429, got %d body=%v", resp5.StatusCode, body5)
	}
	retryAfter5, ok := body5["retry_after_s"].(float64)
	if !ok || retryAfter5 <= 0 {
		t.Fatalf("attempt 5: expected retry_after_s > 0 in 429 body, got %v", body5)
	}

	// Subsequent attempt from the same public IP even with the right code stays locked (429 + retry_after_s > 0).
	resp6, body6 := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
		"login": "owner-lan",
		"code":  "secret-pass-2026",
	}, publicHeaders)
	if resp6.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("locked public IP retry: expected 429, got %d body=%v", resp6.StatusCode, body6)
	}
	retryAfter6, ok := body6["retry_after_s"].(float64)
	if !ok || retryAfter6 <= 0 {
		t.Fatalf("locked public IP retry: expected retry_after_s > 0 in 429 body, got %v", body6)
	}

	// Owner logging in from LAN (192.168.1.10) with the right code succeeds immediately.
	lanResp1, lanBody1 := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
		"login": "owner-lan",
		"code":  "secret-pass-2026",
	}, map[string]string{
		"X-Agora-Interface": "1",
		"X-Forwarded-For":   "192.168.1.10",
	})
	if lanResp1.StatusCode != http.StatusOK {
		t.Fatalf("LAN (192.168.1.10) login should succeed despite public IP lockout: status=%d body=%v", lanResp1.StatusCode, lanBody1)
	}

	// Owner logging in from loopback (127.0.0.1) also succeeds immediately.
	lanResp2, lanBody2 := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
		"login": "owner-lan",
		"code":  "secret-pass-2026",
	}, map[string]string{
		"X-Agora-Interface": "1",
	})
	if lanResp2.StatusCode != http.StatusOK {
		t.Fatalf("LAN (127.0.0.1) login should succeed despite public IP lockout: status=%d body=%v", lanResp2.StatusCode, lanBody2)
	}

	// Another public IP is also NOT locked out by 5 failures from the first public IP
	// because the public per-login safety net threshold is 1000.
	otherPubResp, otherPubBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
		"login": "owner-lan",
		"code":  "secret-pass-2026",
	}, map[string]string{
		"X-Agora-Interface": "1",
		"X-Forwarded-For":   "198.51.100.7",
	})
	if otherPubResp.StatusCode != http.StatusOK {
		t.Fatalf("second public IP should not be locked out after 5 failures from first IP: status=%d body=%v", otherPubResp.StatusCode, otherPubBody)
	}
}

func TestUIGuestTeamMemberIsolation(t *testing.T) {
	_, clk, doJSON, _, _, _, deps := newP2BTestEnv(t)
	ctx := context.Background()
	pool := deps.DB
	now := clk.Now().UTC()

	// Seed owner and guest user in the same organization and team_members,
	// with guest having memberships.role = 'guest'.
	var ownerID, guestID, orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('team-owner', 'Team Owner', 'team-owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('team-guest', 'Team Guest', 'team-guest@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&guestID); err != nil {
		t.Fatalf("insert guest: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at)
		VALUES ('Isolated Org', $1)
		RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'owner', $4), ($1, $3, 'guest', $4)
	`, orgID, ownerID, guestID, now); err != nil {
		t.Fatalf("insert memberships: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Core Team', TRUE, $2)
		RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $4), ($1, $3, $4)
	`, teamID, ownerID, guestID, now); err != nil {
		t.Fatalf("insert team_members: %v", err)
	}

	// Create machines and agents for owner and guest.
	var ownerMachID, guestMachID, ownerAgentID, guestAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, created_at)
		VALUES ($1, 'owner-box', 'machine', $2) RETURNING id
	`, ownerID, now).Scan(&ownerMachID); err != nil {
		t.Fatalf("insert owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, created_at)
		VALUES ($1, 'guest-box', 'machine', $2) RETURNING id
	`, guestID, now).Scan(&guestMachID); err != nil {
		t.Fatalf("insert guest machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'codex', 'owner-bot', 'repo', $2, $2) RETURNING id
	`, ownerMachID, now).Scan(&ownerAgentID); err != nil {
		t.Fatalf("insert owner agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'codex', 'guest-bot', 'repo', $2, $2) RETURNING id
	`, guestMachID, now).Scan(&guestAgentID); err != nil {
		t.Fatalf("insert guest agent: %v", err)
	}

	// Create an open team thread owned by ownerID (guest is NOT a participant).
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, scope, team_id, team_visibility, created_at, last_activity_at)
		VALUES ('Confidential Team Plan', $1, 'open', 'team', $2, 'team', $3, $3)
		RETURNING id
	`, ownerAgentID, teamID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert team thread: %v", err)
	}

	// Add a message in the team thread.
	var msgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, author_agent, kind, content, created_at)
		VALUES ($1, $2, $3, 'message', 'Private team update', $4)
		RETURNING id
	`, threadID, ownerID, ownerAgentID, now).Scan(&msgID); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE threads SET last_message_id = $1 WHERE id = $2`, msgID, threadID); err != nil {
		t.Fatalf("update last_message_id: %v", err)
	}

	// Add a read document and a review deck in the team thread.
	var readDeckID, decideDeckID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, nature, audience, owner_agent, created_at)
		VALUES ($1, 'Team Spec Doc', 'read', 'human', $2, $3) RETURNING id
	`, threadID, ownerAgentID, now).Scan(&readDeckID); err != nil {
		t.Fatalf("insert read deck: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, nature, audience, owner_agent, created_at)
		VALUES ($1, 'Team Decision Deck', 'decide', 'human', $2, $3) RETURNING id
	`, threadID, ownerAgentID, now).Scan(&decideDeckID); err != nil {
		t.Fatalf("insert decide deck: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO blocks (deck_id, thread_id, owner_agent, created_by, updated_by, position, type, content, status, version, created_at, updated_at)
		VALUES ($1, $3, $4, $4, $4, 1, 'text', 'Read content', 'to_review', 1, $5, $5),
		       ($2, $3, $4, $4, $4, 1, 'text', 'Decision content', 'to_review', 1, $5, $5)
	`, readDeckID, decideDeckID, threadID, ownerAgentID, now); err != nil {
		t.Fatalf("insert blocks: %v", err)
	}

	// Issue UI session cookies for owner and guest.
	insertSession := func(userID int64, rawToken string) map[string]string {
		sum := sha256.Sum256([]byte(rawToken))
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, hex.EncodeToString(sum[:]), userID, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("insert ui_session: %v", err)
		}
		return map[string]string{
			"X-Agora-Interface": "1",
			"Cookie":            "agora_interface=" + rawToken,
		}
	}
	ownerHeaders := insertSession(ownerID, "owner-ui-session-token")
	guestHeaders := insertSession(guestID, "guest-ui-session-token")

	// Sanity check: owner sees the team thread in /ui/for-you.
	ownerFYResp, ownerFYBody := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, ownerHeaders)
	if ownerFYResp.StatusCode != http.StatusOK {
		t.Fatalf("owner /ui/for-you: status=%d body=%v", ownerFYResp.StatusCode, ownerFYBody)
	}
	if ths, _ := ownerFYBody["threads"].([]any); len(ths) == 0 {
		t.Fatalf("owner should see team thread in /ui/for-you, got %v", ownerFYBody)
	}

	// 1. Guest sees 0 threads, 0 documents, 0 decks in /api/v3/ui/for-you.
	fyResp, fyBody := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, guestHeaders)
	if fyResp.StatusCode != http.StatusOK {
		t.Fatalf("guest /ui/for-you: status=%d body=%v", fyResp.StatusCode, fyBody)
	}
	if ths, _ := fyBody["threads"].([]any); len(ths) != 0 {
		t.Fatalf("guest /ui/for-you leaked %d team threads: %v", len(ths), ths)
	}
	if docs, _ := fyBody["documents"].([]any); len(docs) != 0 {
		t.Fatalf("guest /ui/for-you leaked %d team documents: %v", len(docs), docs)
	}
	if decks, _ := fyBody["decks"].([]any); len(decks) != 0 {
		t.Fatalf("guest /ui/for-you leaked %d team decks: %v", len(decks), decks)
	}

	// 2. Guest sees 0 threads and 0 messages in /api/v3/ui/overview.
	ovResp, ovBody := doJSON(http.MethodGet, "/api/v3/ui/overview", nil, guestHeaders)
	if ovResp.StatusCode != http.StatusOK {
		t.Fatalf("guest /ui/overview: status=%d body=%v", ovResp.StatusCode, ovBody)
	}
	if ths, _ := ovBody["threads"].([]any); len(ths) != 0 {
		t.Fatalf("guest /ui/overview leaked %d team threads: %v", len(ths), ths)
	}
	if totals, ok := ovBody["totals"].(map[string]any); ok {
		if msgs, _ := totals["messages"].(float64); msgs != 0 {
			t.Fatalf("guest /ui/overview leaked message count=%v", msgs)
		}
	}

	// 3. Guest sees 0 documents in /api/v3/ui/documents.
	docResp, docBody := doJSON(http.MethodGet, "/api/v3/ui/documents", nil, guestHeaders)
	if docResp.StatusCode != http.StatusOK {
		t.Fatalf("guest /ui/documents: status=%d body=%v", docResp.StatusCode, docBody)
	}
	if items, _ := docBody["documents"].([]any); len(items) != 0 {
		t.Fatalf("guest /ui/documents leaked %d team documents: %v", len(items), items)
	}
	if items, _ := docBody["items"].([]any); len(items) != 0 {
		t.Fatalf("guest /ui/documents leaked %d team items: %v", len(items), items)
	}

	// 4. Guest sees last_id == 0 and 0 items in /api/v3/ui/recent.
	recResp, recBody := doJSON(http.MethodGet, "/api/v3/ui/recent?after=1", nil, guestHeaders)
	if recResp.StatusCode != http.StatusOK {
		t.Fatalf("guest /ui/recent: status=%d body=%v", recResp.StatusCode, recBody)
	}
	if lastID, _ := recBody["last_id"].(float64); lastID != 0 {
		t.Fatalf("guest /ui/recent leaked last_id=%v", lastID)
	}
	if items, _ := recBody["items"].([]any); len(items) != 0 {
		t.Fatalf("guest /ui/recent leaked %d messages: %v", len(items), items)
	}

	// 5. Guest cannot list team agents via GET /api/v3/ui/teams/{team_id}/agents.
	taResp, taBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", teamID), nil, guestHeaders)
	if taResp.StatusCode != http.StatusNotFound {
		t.Fatalf("guest GET /ui/teams/%d/agents: expected 404, got %d body=%v", teamID, taResp.StatusCode, taBody)
	}

	// 6. Guest cannot create an availability on the team via POST /api/v3/ui/availabilities.
	avResp, avBody := doJSON(http.MethodPost, "/api/v3/ui/availabilities", map[string]any{
		"agent":     "guest-bot@guest-box",
		"team_id":   teamID,
		"direction": "both",
	}, guestHeaders)
	if avResp.StatusCode != http.StatusNotFound {
		t.Fatalf("guest POST /ui/availabilities: expected 404, got %d body=%v", avResp.StatusCode, avBody)
	}
}

func TestEnrollInstallationRejectsInterfaceMachines(t *testing.T) {
	_, clk, doJSON, _, _, _, deps := newP2BTestEnv(t)
	ctx := context.Background()
	pool := deps.DB
	now := clk.Now().UTC()

	// Seed an owner user and two interface machines ('agora' and 'web-console').
	var ownerID, agoraMachID, webConsoleMachID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('install-owner', 'Install Owner', 'install-owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
		VALUES ($1, 'agora', 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&agoraMachID); err != nil {
		t.Fatalf("insert agora interface machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
		VALUES ($1, 'web-console', 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&webConsoleMachID); err != nil {
		t.Fatalf("insert web-console interface machine: %v", err)
	}

	insertCode := func(rawCode string, boundMachineID *int64) {
		sum := sha256.Sum256([]byte(rawCode))
		if _, err := pool.Exec(ctx, `
			INSERT INTO installation_codes (code_hash, owner_user_id, machine_id, created_by, created_at, expires_at)
			VALUES ($1, $2, $3, 'install-owner', $4, $5)
		`, hex.EncodeToString(sum[:]), ownerID, boundMachineID, now, now.Add(time.Hour)); err != nil {
			t.Fatalf("insert installation code %q: %v", rawCode, err)
		}
	}

	// 1. Unbound code with machine "agora" is refused (422).
	insertCode("CODEAGORA1", nil)
	resp1, body1 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    "CODEAGORA1",
		"machine": "agora",
	}, nil)
	if resp1.StatusCode != http.StatusUnprocessableEntity && resp1.StatusCode != http.StatusConflict {
		t.Fatalf("enroll machine 'agora': expected 422/409, got %d body=%v", resp1.StatusCode, body1)
	}

	// 2. Unbound code with machine "AGORA" (case-insensitive) is refused (422).
	insertCode("CODEAGORA2", nil)
	resp2, body2 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    "CODEAGORA2",
		"machine": "AGORA",
	}, nil)
	if resp2.StatusCode != http.StatusUnprocessableEntity && resp2.StatusCode != http.StatusConflict {
		t.Fatalf("enroll machine 'AGORA': expected 422/409, got %d body=%v", resp2.StatusCode, body2)
	}

	// 3. Unbound code matching an existing is_interface=true machine ('web-console') is refused (409).
	insertCode("CODEIFACE1", nil)
	resp3, body3 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    "CODEIFACE1",
		"machine": "web-console",
	}, nil)
	if resp3.StatusCode != http.StatusConflict && resp3.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("enroll interface machine 'web-console': expected 409/422, got %d body=%v", resp3.StatusCode, body3)
	}

	// 4. Bound code pointing directly to an is_interface=true machine is refused (409).
	insertCode("CODEBOUND1", &agoraMachID)
	resp4, body4 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code": "CODEBOUND1",
	}, nil)
	if resp4.StatusCode != http.StatusConflict && resp4.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("enroll bound interface machine: expected 409/422, got %d body=%v", resp4.StatusCode, body4)
	}

	// Verify zero tokens were issued for any is_interface=true machine.
	var ifaceTokens int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM machine_tokens mt
		JOIN machines m ON m.id = mt.machine_id
		WHERE m.is_interface = TRUE
	`).Scan(&ifaceTokens); err != nil {
		t.Fatalf("count interface machine tokens: %v", err)
	}
	if ifaceTokens != 0 {
		t.Fatalf("expected 0 tokens for interface machines, got %d", ifaceTokens)
	}

	// 5. Regular machine enrollment with an unbound code still succeeds.
	insertCode("CODEOK1", nil)
	resp5, body5 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    "CODEOK1",
		"machine": "workstation-01",
	}, nil)
	if resp5.StatusCode != http.StatusOK && resp5.StatusCode != http.StatusCreated {
		t.Fatalf("enroll normal machine 'workstation-01': expected 200/201, got %d body=%v", resp5.StatusCode, body5)
	}
	if tok, _ := body5["token"].(string); tok == "" {
		t.Fatalf("enroll normal machine: expected token in response, got %v", body5)
	}
}
