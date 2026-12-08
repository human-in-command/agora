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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

func TestStaticCSPHeaders(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><html><body>UI</body></html>"), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	guestDir := filepath.Join(staticDir, "passerelle")
	if err := os.MkdirAll(guestDir, 0o700); err != nil {
		t.Fatalf("mkdir passerelle: %v", err)
	}
	if err := os.WriteFile(filepath.Join(guestDir, "index.html"), []byte("<!doctype html><html><body>Guest</body></html>"), 0o600); err != nil {
		t.Fatalf("write guest index.html: %v", err)
	}

	rt := NewRouter(Dependencies{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock:     &mutableTestClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)},
		StaticDir: staticDir,
	})

	requiredDirectives := []string{
		"default-src 'self'",
		"script-src 'self'",
		"connect-src 'self'",
		"img-src 'self' data: https:",
		"font-src 'self'",
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'none'",
		"'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='",
		"'sha256-9xjtvxMT1ApHlgn9ohbh2FNfvK5Tqtzy94BjfXBeMSY='",
		"'sha256-yfc2FhpkFR0EAy3T+zDsaAFGXSP9B3ELNvaJKDzNhkk='",
		"'sha256-0/4q5IwejFb2zgHlQwwtwmGHS8ZbXE1kmz/TkRFlZ7M='",
	}

	for _, path := range []string{"/", "/guest", "/passerelle"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		rt.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Fatalf("GET %s missing Content-Security-Policy header", path)
		}
		for _, want := range requiredDirectives {
			if !strings.Contains(csp, want) {
				t.Errorf("GET %s CSP missing %q; got %q", path, want, csp)
			}
		}
	}
}

func TestReadInterfaceCookie_RejectsLANCookieFromPublicIP(t *testing.T) {
	// LAN client with non-Secure agora_interface cookie is accepted.
	lanReq := httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
	lanReq.RemoteAddr = "192.168.1.42:54321"
	lanReq.AddCookie(&http.Cookie{Name: "agora_interface", Value: "lan-tok"})
	if got := readInterfaceCookie(lanReq); got != "lan-tok" {
		t.Fatalf("LAN agora_interface = %q, want lan-tok", got)
	}

	// Public client (direct or via loopback reverse proxy X-Forwarded-For) MUST NOT accept agora_interface.
	pubReq := httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
	pubReq.RemoteAddr = "127.0.0.1:54321"
	pubReq.Header.Set("X-Forwarded-For", "203.0.113.42")
	pubReq.AddCookie(&http.Cookie{Name: "agora_interface", Value: "stolen-lan-tok"})
	if got := readInterfaceCookie(pubReq); got != "" {
		t.Fatalf("public IP accepted non-Secure agora_interface cookie: got %q, want empty", got)
	}

	// Public client WITH __Host-agora_interface IS accepted.
	pubHostReq := httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
	pubHostReq.RemoteAddr = "127.0.0.1:54321"
	pubHostReq.Header.Set("X-Forwarded-For", "203.0.113.42")
	pubHostReq.AddCookie(&http.Cookie{Name: "__Host-agora_interface", Value: "secure-host-tok"})
	pubHostReq.AddCookie(&http.Cookie{Name: "agora_interface", Value: "stolen-lan-tok"})
	if got := readInterfaceCookie(pubHostReq); got != "secure-host-tok" {
		t.Fatalf("public IP __Host-agora_interface = %q, want secure-host-tok", got)
	}
}

func TestSecuritySealing_PG17(t *testing.T) {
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
	ephem := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephem)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	authSvc.SetEphemeralStore(ephem)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephem, clk, "test-sec-seal")
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-sec-seal")

	rt := NewRouter(Dependencies{
		Logger:        logger,
		Clock:         clk,
		Version:       "test-sec-seal",
		DB:            pool,
		Ephemeral:     ephem,
		EventBus:      bus,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projSvc,
		UI:            uiSvc,
	})
	srv := httptest.NewServer(rt)
	t.Cleanup(srv.Close)

	doJSON := func(method, path string, body any, headers map[string]string, cookies []*http.Cookie) (*http.Response, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		rawBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var decoded map[string]any
		_ = json.Unmarshal(rawBytes, &decoded)
		return resp, decoded, string(rawBytes)
	}

	// Setup User A (platform admin) and User B (standard team member).
	setupResp, _, setupRaw := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner-a",
		"email":             "owner-a@example.test",
		"display_name":      "Owner A",
		"organization_name": "Sec Org",
		"personal_code":     "SecSealA!2026",
	}, map[string]string{"X-Agora-Interface": "1"}, nil)
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup owner-a: status=%d body=%s", setupResp.StatusCode, setupRaw)
	}
	var cookieA *http.Cookie
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			cookieA = c
		}
	}
	if cookieA == nil {
		t.Fatalf("missing UI cookie for owner-a")
	}

	var orgID, userAID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM organizations LIMIT 1`).Scan(&orgID); err != nil {
		t.Fatalf("query org: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner-a'`).Scan(&userAID); err != nil {
		t.Fatalf("query userA: %v", err)
	}

	var userBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('member-b', 'Member B', 'member-b@example.test', FALSE, $1)
		RETURNING id
	`, now).Scan(&userBID); err != nil {
		t.Fatalf("insert userB: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'member', $3)
	`, orgID, userBID, now); err != nil {
		t.Fatalf("insert membership B: %v", err)
	}
	rawCookieB := "ui-tok-member-b"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(rawCookieB), userBID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert ui_session B: %v", err)
	}
	cookieB := &http.Cookie{Name: "agora_interface", Value: rawCookieB}

	var teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, created_at)
		VALUES ($1, 'AlphaTeam', $2)
		RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	for _, uid := range []int64{userAID, userBID} {
		if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3)`, teamID, uid, now); err != nil {
			t.Fatalf("insert team member %d: %v", uid, err)
		}
	}

	// --- 1. P1-04: Protect GET /api/v3/enroll/{code} ---
	t.Run("P1-04_GetEnrollmentRequiresAdmin", func(t *testing.T) {
		enrResp, enrBody, enrRaw := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": "secret-workstation",
			"account": "owner-a",
		}, nil, nil)
		if enrResp.StatusCode != http.StatusCreated {
			t.Fatalf("POST /enroll status=%d body=%s", enrResp.StatusCode, enrRaw)
		}
		userCode, _ := enrBody["user_code"].(string)

		// Anonymous caller MUST receive 401.
		anonResp, _, anonRaw := doJSON(http.MethodGet, "/api/v3/enroll/"+userCode, nil, nil, nil)
		if anonResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous GET /api/v3/enroll/%s status=%d, want 401: %s", userCode, anonResp.StatusCode, anonRaw)
		}

		// Non-admin user MUST receive 403.
		nonAdminResp, _, nonAdminRaw := doJSON(http.MethodGet, "/api/v3/enroll/"+userCode, nil, map[string]string{"X-Agora-Interface": "1"}, []*http.Cookie{cookieB})
		if nonAdminResp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin GET /api/v3/enroll/%s status=%d, want 403: %s", userCode, nonAdminResp.StatusCode, nonAdminRaw)
		}

		// Platform admin MUST receive 200.
		adminResp, adminBody, adminRaw := doJSON(http.MethodGet, "/api/v3/enroll/"+userCode, nil, map[string]string{"X-Agora-Interface": "1"}, []*http.Cookie{cookieA})
		if adminResp.StatusCode != http.StatusOK || adminBody["machine"] != "secret-workstation" {
			t.Fatalf("admin GET /api/v3/enroll/%s status=%d body=%s", userCode, adminResp.StatusCode, adminRaw)
		}
	})

	// --- 2. P1-02: Public IP rejects non-Secure agora_interface cookie on UI endpoints ---
	t.Run("P1-02_PublicIPRejectsLANCookie", func(t *testing.T) {
		// Direct LAN request with agora_interface works.
		lanResp, lanBody, _ := doJSON(http.MethodGet, "/api/v3/ui/session", nil, map[string]string{"X-Agora-Interface": "1"}, []*http.Cookie{cookieB})
		if lanResp.StatusCode != http.StatusOK || lanBody["authenticated"] != true {
			t.Fatalf("LAN /ui/session with agora_interface failed: status=%d body=%v", lanResp.StatusCode, lanBody)
		}

		// Public IP (via X-Forwarded-For from loopback test server) with agora_interface MUST be unauthenticated.
		pubResp, pubBody, _ := doJSON(http.MethodGet, "/api/v3/ui/session", nil, map[string]string{
			"X-Agora-Interface": "1",
			"X-Forwarded-For":   "203.0.113.99",
		}, []*http.Cookie{cookieB})
		if pubResp.StatusCode != http.StatusOK || pubBody["authenticated"] != false {
			t.Fatalf("public IP /ui/session accepted agora_interface cookie: status=%d body=%v", pubResp.StatusCode, pubBody)
		}

		// Public IP with agora_interface hitting protected /ui/for-you MUST get 401.
		forYouPub, _, _ := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, map[string]string{
			"X-Agora-Interface": "1",
			"X-Forwarded-For":   "203.0.113.99",
		}, []*http.Cookie{cookieB})
		if forYouPub.StatusCode != http.StatusUnauthorized {
			t.Fatalf("public IP /ui/for-you with agora_interface status=%d, want 401", forYouPub.StatusCode)
		}

		// Public IP with __Host-agora_interface IS accepted.
		hostCookieB := &http.Cookie{Name: "__Host-agora_interface", Value: rawCookieB}
		pubHostResp, pubHostBody, _ := doJSON(http.MethodGet, "/api/v3/ui/session", nil, map[string]string{
			"X-Agora-Interface": "1",
			"X-Forwarded-For":   "203.0.113.99",
		}, []*http.Cookie{hostCookieB})
		if pubHostResp.StatusCode != http.StatusOK || pubHostBody["authenticated"] != true {
			t.Fatalf("public IP /ui/session with __Host-agora_interface failed: status=%d body=%v", pubHostResp.StatusCode, pubHostBody)
		}
	})

	// Seed machines, agents, and sessions for User A and User B to test P0-03 & P0-05.
	var machAID, machBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, is_operator, is_interface, created_at)
		VALUES ('alpha-vault-box', 'machine', $1, FALSE, FALSE, $2) RETURNING id
	`, userAID, now).Scan(&machAID); err != nil {
		t.Fatalf("insert machine A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, is_operator, is_interface, created_at)
		VALUES ('beta-workstation', 'machine', $1, FALSE, FALSE, $2) RETURNING id
	`, userBID, now).Scan(&machBID); err != nil {
		t.Fatalf("insert machine B: %v", err)
	}

	// Token for machine B so agent B can call agent API routes (/threads/{id}/requests, /me/requests).
	rawTokB := "sec-seal-mach-b-token"
	hashTokB := app.SHA256Hex(rawTokB)
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap')
	`, machBID, hashTokB, now); err != nil {
		t.Fatalf("insert machine B token: %v", err)
	}

	var agentAID, agentBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'alpha-worker', 'claude-code', 'alpha-vault-repo', $2, $2) RETURNING id
	`, machAID, now).Scan(&agentAID); err != nil {
		t.Fatalf("insert agent A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'beta-worker', 'gemini', 'beta-repo', $2, $2) RETURNING id
	`, machBID, now).Scan(&agentBID); err != nil {
		t.Fatalf("insert agent B: %v", err)
	}

	// Two sessions for agent A: predecessor av000 -> handed off to av001 (to test overview handoffCodes/chainCode).
	var sessA0ID, sessA1ID, sessBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, repo_root, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'av000', 'claude-code', 'Alpha Prev', '/srv/alpha-vault-repo', 'push', $2, $3, $3, 'detached') RETURNING id
	`, agentAID, now.Add(-10*time.Minute), now.Add(-5*time.Minute)).Scan(&sessA0ID); err != nil {
		t.Fatalf("insert sessA0: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, repo_root, wake_mode, started_at, last_seen_at, relaunch_of)
		VALUES ($1, 'av001', 'claude-code', 'Alpha Liaison', '/srv/alpha-vault-repo', 'push', $2, $2, $3) RETURNING id
	`, agentAID, now, sessA0ID).Scan(&sessA1ID); err != nil {
		t.Fatalf("insert sessA1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, repo_root, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'bw001', 'gemini', 'Beta Liaison', '/srv/beta-repo', 'push', $2, $2) RETURNING id
	`, agentBID, now).Scan(&sessBID); err != nil {
		t.Fatalf("insert sessB: %v", err)
	}

	// Active availabilities for agent A (av001) and agent B (bw001) on AlphaTeam.
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5), ($6, $2, 'both', $7, $4, $8)
	`, agentAID, teamID, userAID, now, sessA1ID, agentBID, userBID, sessBID); err != nil {
		t.Fatalf("insert availabilities: %v", err)
	}

	// Shared team thread with a request message from agent A targeting agent A & agent B, a wakeup by agent A, and a document by agent A.
	var sharedTID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, team_id, team_visibility, created_by, created_at, last_activity_at)
		VALUES ('Shared Security Thread', 'open', 'team', $1, 'team', $2, $3, $3)
		RETURNING id
	`, teamID, agentAID, now).Scan(&sharedTID); err != nil {
		t.Fatalf("insert shared thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'member', $4, 0), ($1, $5, $6, 'member', $4, 0)
	`, sharedTID, agentAID, sessA1ID, now, agentBID, sessBID); err != nil {
		t.Fatalf("insert participants: %v", err)
	}

	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, team_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'request', $3, $4, 'Please review the shared API spec', $5)
		RETURNING id
	`, sharedTID, teamID, agentAID, sessA1ID, now).Scan(&reqMsgID); err != nil {
		t.Fatalf("insert request message: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE threads SET last_message_id = $1 WHERE id = $2`, reqMsgID, sharedTID); err != nil {
		t.Fatalf("update thread last_message_id: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO request_statuses (message_id, agent_id, session_id)
		VALUES ($1, $2, $3), ($1, $4, $5)
	`, reqMsgID, agentAID, sessA1ID, agentBID, sessBID); err != nil {
		t.Fatalf("insert request statuses: %v", err)
	}

	// Document authored by agent A in the shared thread.
	var docID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO documents (thread_id, title, content, created_by, created_at)
		VALUES ($1, 'Shared Spec', 'Spec content', $2, $3) RETURNING id
	`, sharedTID, agentAID, now).Scan(&docID); err != nil {
		t.Fatalf("insert document: %v", err)
	}

	// Wakeup set by agent A (session av001) on the shared thread.
	if _, err := pool.Exec(ctx, `
		INSERT INTO wakeups (thread_id, number, body, state, first_fire_at, ends_at, next_fire_at, set_at, set_by_agent, set_by_session)
		VALUES ($1, 1, 'Check progress', 'active', $2, $3, $2, $4, $5, $6)
	`, sharedTID, now.Add(time.Hour), now.Add(24*time.Hour), now, agentAID, sessA1ID); err != nil {
		t.Fatalf("insert wakeup: %v", err)
	}

	// Mark agent A's session av001 as actively working in ephemeral presence.
	_ = ephem.UpsertPresence(ctx, ports.SessionPresence{
		SessionID:     sessA1ID,
		Presence:      "busy",
		ActivityState: "working",
		ActivityAt:    &now,
		LastSeenAt:    now,
	}, 5*time.Minute)

	// --- 3. P0-03: 6 cross-owner masking surfaces + external anti-injection marker ---
	t.Run("P0-03_CrossOwnerMaskingAllSurfaces", func(t *testing.T) {
		forbidden := []string{"alpha-vault-box", "alpha-vault-repo", "av001", "av000"}
		uiHdrsB := map[string]string{"X-Agora-Interface": "1"}
		agentHdrsB := map[string]string{
			"X-Agora-Token":   rawTokB,
			"X-Agora-Session": "bw001",
		}

		// (1) GET /api/v3/ui/for-you as User B
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, uiHdrsB, []*http.Cookie{cookieB})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/for-you status=%d body=%s", resp.StatusCode, raw)
		}
		for _, bad := range forbidden {
			if strings.Contains(raw, bad) {
				t.Errorf("SECURITY LEAK: /ui/for-you exposed %q to userB: %s", bad, raw)
			}
		}
		if threads, ok := body["open_threads"].([]any); ok && len(threads) > 0 {
			th0 := threads[0].(map[string]any)
			if exs, ok := th0["excerpts"].([]any); ok && len(exs) > 0 {
				ex0 := exs[0].(map[string]any)
				if ex0["external"] != true {
					t.Errorf("expected foreign excerpt in /ui/for-you to carry external=true, got %v", ex0)
				}
			}
		}

		// (2) GET /api/v3/ui/overview as User B (chain & handoff_codes must not leak av000)
		ovResp, ovBody, ovRaw := doJSON(http.MethodGet, "/api/v3/ui/overview", nil, uiHdrsB, []*http.Cookie{cookieB})
		if ovResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/overview status=%d body=%s", ovResp.StatusCode, ovRaw)
		}
		if strings.Contains(ovRaw, "av000") || strings.Contains(ovRaw, "alpha-vault-box") || strings.Contains(ovRaw, "alpha-vault-repo") {
			t.Errorf("SECURITY LEAK: /ui/overview leaked foreign chain/machine/repo: %s", ovRaw)
		}
		if win, ok := ovBody["window"].(map[string]any); ok {
			if sessions, ok := win["sessions"].([]any); ok {
				for _, s := range sessions {
					sm := s.(map[string]any)
					if sm["is_mine"] == false {
						if sm["chain"] != "" {
							t.Errorf("expected foreign overview session chain=\"\", got %v", sm["chain"])
						}
						if hc, _ := sm["handoff_codes"].([]any); len(hc) != 0 {
							t.Errorf("expected foreign overview session handoff_codes=[], got %v", hc)
						}
					}
				}
			}
		}

		// (3a) GET /api/v3/threads/{id}/requests as Agent B
		trResp, trBody, trRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/requests", sharedTID), nil, agentHdrsB, nil)
		if trResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /threads/%d/requests status=%d body=%s", sharedTID, trResp.StatusCode, trRaw)
		}
		for _, bad := range forbidden {
			if strings.Contains(trRaw, bad) {
				t.Errorf("SECURITY LEAK: /threads/%d/requests exposed %q to agentB: %s", sharedTID, bad, trRaw)
			}
		}
		trItems, _ := trBody["items"].([]any)
		if len(trItems) != 1 {
			t.Fatalf("expected 1 request item, got %d", len(trItems))
		}
		tr0 := trItems[0].(map[string]any)
		if ext, ok := tr0["external"].(map[string]any); !ok || ext["name"] == "" {
			t.Errorf("expected anti-injection external marker on /threads/{id}/requests item, got %v", tr0["external"])
		}

		// (3b) GET /api/v3/me/requests as Agent B
		mrResp, mrBody, mrRaw := doJSON(http.MethodGet, "/api/v3/me/requests", nil, agentHdrsB, nil)
		if mrResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /me/requests status=%d body=%s", mrResp.StatusCode, mrRaw)
		}
		for _, bad := range forbidden {
			if strings.Contains(mrRaw, bad) {
				t.Errorf("SECURITY LEAK: /me/requests exposed %q to agentB: %s", bad, mrRaw)
			}
		}
		mrItems, _ := mrBody["items"].([]any)
		if len(mrItems) != 1 {
			t.Fatalf("expected 1 /me/requests item, got %d", len(mrItems))
		}
		mr0 := mrItems[0].(map[string]any)
		if ext, ok := mr0["external"].(map[string]any); !ok || ext["name"] == "" {
			t.Errorf("expected anti-injection external marker on /me/requests item, got %v", mr0["external"])
		}

		// (3c) GET /api/v3/threads/{id}/messages as Agent B (request statuses recipient masking)
		tmResp, _, tmRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), nil, agentHdrsB, nil)
		if tmResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /threads/%d/messages status=%d body=%s", sharedTID, tmResp.StatusCode, tmRaw)
		}
		for _, bad := range forbidden {
			if strings.Contains(tmRaw, bad) {
				t.Errorf("SECURITY LEAK: /threads/%d/messages exposed %q to agentB: %s", sharedTID, bad, tmRaw)
			}
		}

		// (4) GET /api/v3/ui/documents & GET /api/v3/ui/documents/{id} as User B
		dlResp, dlBody, dlRaw := doJSON(http.MethodGet, "/api/v3/ui/documents", nil, uiHdrsB, []*http.Cookie{cookieB})
		if dlResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/documents status=%d body=%s", dlResp.StatusCode, dlRaw)
		}
		if strings.Contains(dlRaw, "alpha-vault-box") {
			t.Errorf("SECURITY LEAK: /ui/documents exposed foreign machine: %s", dlRaw)
		}
		if docs, ok := dlBody["documents"].([]any); ok && len(docs) > 0 {
			auth := docs[0].(map[string]any)["author"].(map[string]any)
			if auth["handle"] != nil || auth["machine"] != nil || auth["external"] != true {
				t.Errorf("expected masked foreign author in /ui/documents, got %v", auth)
			}
		}

		dgResp, dgBody, dgRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/documents/%d", docID), nil, uiHdrsB, []*http.Cookie{cookieB})
		if dgResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/documents/%d status=%d body=%s", docID, dgResp.StatusCode, dgRaw)
		}
		if strings.Contains(dgRaw, "alpha-vault-box") {
			t.Errorf("SECURITY LEAK: /ui/documents/%d exposed foreign machine: %s", docID, dgRaw)
		}
		dgAuth := dgBody["author"].(map[string]any)
		if dgAuth["handle"] != nil || dgAuth["machine"] != nil || dgAuth["external"] != true {
			t.Errorf("expected masked foreign author in /ui/documents/{id}, got %v", dgAuth)
		}

		// (4b) GET /api/v3/ui/messages/{id}/thread as User B: a visible message resolves; a
		// message of owner A's personal thread and a non-existent one answer identically.
		var privTID, privMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, state, scope, owner_user_id, created_by, created_at, last_activity_at)
			VALUES ('Private A thread', 'open', 'personal', $1, $2, $3, $3)
			RETURNING id
		`, userAID, agentAID, now).Scan(&privTID); err != nil {
			t.Fatalf("insert private thread: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'private note', $4)
			RETURNING id
		`, privTID, userAID, agentAID, now).Scan(&privMsgID); err != nil {
			t.Fatalf("insert private message: %v", err)
		}
		okResp, okBody, okRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/messages/%d/thread", reqMsgID), nil, uiHdrsB, []*http.Cookie{cookieB})
		if okResp.StatusCode != http.StatusOK || int64(okBody["thread_id"].(float64)) != sharedTID {
			t.Errorf("visible message: status=%d body=%s", okResp.StatusCode, okRaw)
		}
		hidResp, _, hidRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/messages/%d/thread", privMsgID), nil, uiHdrsB, []*http.Cookie{cookieB})
		noneResp, _, noneRaw := doJSON(http.MethodGet, "/api/v3/ui/messages/999999999/thread", nil, uiHdrsB, []*http.Cookie{cookieB})
		if hidResp.StatusCode != http.StatusNotFound || noneResp.StatusCode != http.StatusNotFound {
			t.Errorf("inaccessible=%d non-existent=%d, want both 404", hidResp.StatusCode, noneResp.StatusCode)
		}
		if strings.Contains(hidRaw, "Private A") {
			t.Errorf("SECURITY LEAK: inaccessible message response leaks the thread: %s", hidRaw)
		}
		if hidRaw != noneRaw {
			t.Logf("note: inaccessible vs non-existent bodies differ (request ids?): %s vs %s", hidRaw, noneRaw)
		}

		// (4c) Batched refs enrichment on GET /api/v3/threads/{id}/messages as User B:
		// visible refs (including unified decks) resolve with titles; a thread-scoped ref
		// T/M or T/D where T is visible but M/D belongs to an invisible thread is omitted with zero leak.
		var privDocID, sharedDeckID, privDeckID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO documents (thread_id, title, content, created_by, created_at)
			VALUES ($1, 'Secret A doc', 'secret body', $2, $3)
			RETURNING id
		`, privTID, agentAID, now).Scan(&privDocID); err != nil {
			t.Fatalf("insert private doc: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_at)
			VALUES ($1, 'Shared deck spec', $2, $3)
			RETURNING id
		`, sharedTID, agentAID, now).Scan(&sharedDeckID); err != nil {
			t.Fatalf("insert shared deck: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_at)
			VALUES ($1, 'Secret A deck', $2, $3)
			RETURNING id
		`, privTID, agentAID, now).Scan(&privDeckID); err != nil {
			t.Fatalf("insert private deck: %v", err)
		}
		refContent := fmt.Sprintf(
			"refs: [[thread:%d]] [[thread:%d]] [[msg:%d/%d]] [[msg:%d/%d]] [[doc:%d/%d]] [[doc:%d/%d]] [[doc:%d/%d]] [[doc:%d/%d]] [[msg:999999999]]",
			sharedTID, privTID, sharedTID, reqMsgID, sharedTID, privMsgID,
			sharedTID, docID, sharedTID, privDocID,
			sharedTID, sharedDeckID, sharedTID, privDeckID,
		)
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, team_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, $5)
		`, sharedTID, teamID, agentAID, refContent, now.Add(time.Second)); err != nil {
			t.Fatalf("insert ref test message: %v", err)
		}
		refResp, refBody, refRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), nil, uiHdrsB, []*http.Cookie{cookieB})
		if refResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /threads/%d/messages as userB status=%d body=%s", sharedTID, refResp.StatusCode, refRaw)
		}
		for _, bad := range []string{"Private A thread", "Secret A doc", "Secret A deck", "alpha-vault-box", "alpha-worker"} {
			if strings.Contains(refRaw, bad) {
				t.Errorf("SECURITY LEAK: /threads/%d/messages refs exposed %q to userB: %s", sharedTID, bad, refRaw)
			}
		}
		refsObj, _ := refBody["refs"].(map[string]any)
		if refsObj == nil {
			t.Fatalf("expected refs map in /threads/%d/messages response, got %s", sharedTID, refRaw)
		}
		rThreads, _ := refsObj["threads"].(map[string]any)
		if _, ok := rThreads[fmt.Sprintf("%d", sharedTID)]; !ok {
			t.Errorf("expected visible thread %d in refs.threads, got %v", sharedTID, rThreads)
		}
		if _, leaked := rThreads[fmt.Sprintf("%d", privTID)]; leaked {
			t.Errorf("SECURITY LEAK: invisible thread %d present in refs.threads", privTID)
		}
		rMsgs, _ := refsObj["messages"].(map[string]any)
		if mEntry, ok := rMsgs[fmt.Sprintf("%d", reqMsgID)].(map[string]any); !ok || int64(mEntry["thread_id"].(float64)) != sharedTID {
			t.Errorf("expected visible message %d in refs.messages with thread_id=%d, got %v", reqMsgID, sharedTID, rMsgs)
		}
		if _, leaked := rMsgs[fmt.Sprintf("%d", privMsgID)]; leaked {
			t.Errorf("SECURITY LEAK: invisible message %d present in refs.messages when referenced under visible thread %d", privMsgID, sharedTID)
		}
		if _, ghost := rMsgs["999999999"]; ghost {
			t.Errorf("unexpected non-existent message 999999999 in refs.messages")
		}
		rDocs, _ := refsObj["documents"].(map[string]any)
		if dEntry, ok := rDocs[fmt.Sprintf("%d", docID)].(map[string]any); !ok || int64(dEntry["thread_id"].(float64)) != sharedTID {
			t.Errorf("expected visible doc %d in refs.documents with thread_id=%d, got %v", docID, sharedTID, rDocs)
		}
		if _, leaked := rDocs[fmt.Sprintf("%d", privDocID)]; leaked {
			t.Errorf("SECURITY LEAK: invisible doc %d present in refs.documents when referenced under visible thread %d", privDocID, sharedTID)
		}
		rDecks, _ := refsObj["decks"].(map[string]any)
		if dkEntry, ok := rDecks[fmt.Sprintf("%d/%d", sharedTID, sharedDeckID)].(map[string]any); !ok || int64(dkEntry["thread_id"].(float64)) != sharedTID || dkEntry["title"] != "Shared deck spec" {
			t.Errorf("expected visible deck %d/%d in refs.decks, got %v", sharedTID, sharedDeckID, rDecks)
		}
		if _, leaked := rDecks[fmt.Sprintf("%d", privDeckID)]; leaked {
			t.Errorf("SECURITY LEAK: invisible deck %d present in refs.decks", privDeckID)
		}
		if _, leaked := rDecks[fmt.Sprintf("%d/%d", sharedTID, privDeckID)]; leaked {
			t.Errorf("SECURITY LEAK: invisible deck %d/%d present in refs.decks", sharedTID, privDeckID)
		}

		// (4d) GET /api/v3/ui/decks/{id}/thread as User B: visible deck resolves to its
		// thread; invisible deck answers 404 identically to a non-existent deck (zero leak).
		dkOkResp, dkOkBody, dkOkRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/decks/%d/thread", sharedDeckID), nil, uiHdrsB, []*http.Cookie{cookieB})
		if dkOkResp.StatusCode != http.StatusOK || int64(dkOkBody["thread_id"].(float64)) != sharedTID {
			t.Errorf("GET /ui/decks/%d/thread = %d %s, want 200 thread_id=%d", sharedDeckID, dkOkResp.StatusCode, dkOkRaw, sharedTID)
		}
		dkHidResp, _, dkHidRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/decks/%d/thread", privDeckID), nil, uiHdrsB, []*http.Cookie{cookieB})
		dkNoneResp, _, dkNoneRaw := doJSON(http.MethodGet, "/api/v3/ui/decks/999999999/thread", nil, uiHdrsB, []*http.Cookie{cookieB})
		if dkHidResp.StatusCode != http.StatusNotFound || dkNoneResp.StatusCode != http.StatusNotFound {
			t.Errorf("deck thread resolve statuses: hidden=%d (%s) missing=%d (%s), want both 404",
				dkHidResp.StatusCode, dkHidRaw, dkNoneResp.StatusCode, dkNoneRaw)
		}

		// (5) GET /api/v3/threads/{id} wakeups[] as User B
		thResp, thBody, thRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", sharedTID), nil, uiHdrsB, []*http.Cookie{cookieB})
		if thResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /threads/%d status=%d body=%s", sharedTID, thResp.StatusCode, thRaw)
		}
		for _, bad := range []string{"alpha-vault-box", "alpha-vault-repo", "av000", "alpha-worker"} {
			if strings.Contains(thRaw, bad) {
				t.Errorf("SECURITY LEAK: GET /threads/%d exposed %q to userB: %s", sharedTID, bad, thRaw)
			}
		}
		wakes, _ := thBody["wakeups"].([]any)
		if len(wakes) != 1 {
			t.Fatalf("expected 1 wakeup in GET /threads/%d, got %d", sharedTID, len(wakes))
		}
		w0 := wakes[0].(map[string]any)
		if w0["set_by"] != "agent of Owner A · Claude Code" || w0["set_by_session"] != nil {
			t.Errorf("expected masked foreign wakeup author (set_by=agent of Owner A · Claude Code, set_by_session=nil), got set_by=%v set_by_session=%v", w0["set_by"], w0["set_by_session"])
		}

		// (6) GET /api/v3/activity working_threads as User B (viewer filtering)
		actResp, actBody, actRaw := doJSON(http.MethodGet, "/api/v3/activity", nil, uiHdrsB, []*http.Cookie{cookieB})
		if actResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /activity status=%d body=%s", actResp.StatusCode, actRaw)
		}
		for _, bad := range []string{"alpha-vault-box", "alpha-vault-repo", "av000"} {
			if strings.Contains(actRaw, bad) {
				t.Errorf("SECURITY LEAK: GET /activity exposed %q to userB: %s", bad, actRaw)
			}
		}
		if wt, _ := actBody["working_threads"].(map[string]any); len(wt) != 0 {
			t.Errorf("expected empty working_threads for userB (viewer-filtered), got %v", wt)
		}
	})

	// --- 4. P0-05: Rule 12 in ContentRepo.IsUserThreadMember ---
	t.Run("P0-05_ContentRepoRule12EnforcesTeamAndRole", func(t *testing.T) {
		var partTID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, state, scope, team_id, team_visibility, created_by, created_at, last_activity_at)
			VALUES ('Participants-Only Thread', 'open', 'team', $1, 'participants', $2, $3, $3)
			RETURNING id
		`, teamID, agentAID, now).Scan(&partTID); err != nil {
			t.Fatalf("insert participants thread: %v", err)
		}
		// User B's agent B already has an active liaison availability on AlphaTeam; add it to the thread.
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, partTID, agentBID, sessBID, now); err != nil {
			t.Fatalf("insert participant B: %v", err)
		}

		// While User B is a team member with role='member', ContentRepo.IsUserThreadMember is true.
		ok, err := contentRepo.IsUserThreadMember(ctx, partTID, userBID)
		if err != nil || !ok {
			t.Fatalf("IsUserThreadMember before downgrade = (%v, %v), want (true, nil)", ok, err)
		}

		// Downgrade User B to org role='guest': MUST immediately lose content access even with active availability.
		if _, err := pool.Exec(ctx, `UPDATE memberships SET role = 'guest' WHERE organization_id = $1 AND user_id = $2`, orgID, userBID); err != nil {
			t.Fatalf("downgrade user B to guest: %v", err)
		}
		ok, err = contentRepo.IsUserThreadMember(ctx, partTID, userBID)
		if err != nil || ok {
			t.Fatalf("IsUserThreadMember as guest = (%v, %v), want (false, nil)", ok, err)
		}

		// Restore role='member' but remove User B from team_members: MUST still be false.
		if _, err := pool.Exec(ctx, `UPDATE memberships SET role = 'member' WHERE organization_id = $1 AND user_id = $2`, orgID, userBID); err != nil {
			t.Fatalf("restore user B role: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, teamID, userBID); err != nil {
			t.Fatalf("remove user B from team: %v", err)
		}
		ok, err = contentRepo.IsUserThreadMember(ctx, partTID, userBID)
		if err != nil || ok {
			t.Fatalf("IsUserThreadMember after team removal = (%v, %v), want (false, nil)", ok, err)
		}
	})
}
