package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func TestOriginClassificationAndClientIP(t *testing.T) {
	lanCases := []string{
		"127.0.0.1",
		"::1",
		"10.1.2.3",
		"172.16.0.5",
		"192.168.1.42",
		"169.254.10.20",
		"fe80::1",
		"fd12:3456:789a::1",
		"100.64.0.1",
		"100.127.255.254",
		"::ffff:192.168.1.10",
	}
	for _, ip := range lanCases {
		if got := app.ClassifyOrigin(ip); got != "lan" {
			t.Errorf("ClassifyOrigin(%q) = %q, want lan", ip, got)
		}
	}

	publicCases := []string{
		"8.8.8.8",
		"198.51.100.42",
		"203.0.113.10",
		"2001:db8::1",
		"",
		"not-an-ip",
	}
	for _, ip := range publicCases {
		if got := app.ClassifyOrigin(ip); got != "public" {
			t.Errorf("ClassifyOrigin(%q) = %q, want public", ip, got)
		}
	}

	// Forwarded headers are trusted only when the immediate peer is loopback.
	proxiedReq := httptest.NewRequest(http.MethodPost, "/api/v3/ui/login", nil)
	proxiedReq.RemoteAddr = "127.0.0.1:41234"
	proxiedReq.Header.Set("X-Forwarded-For", "198.51.100.77, 10.0.0.1")
	if got := clientIP(proxiedReq); got != "198.51.100.77" {
		t.Errorf("clientIP(loopback proxy XFF) = %q, want 198.51.100.77", got)
	}

	realIPReq := httptest.NewRequest(http.MethodPost, "/api/v3/ui/login", nil)
	realIPReq.RemoteAddr = "[::1]:41234"
	realIPReq.Header.Set("X-Real-IP", "198.51.100.88")
	if got := clientIP(realIPReq); got != "198.51.100.88" {
		t.Errorf("clientIP(loopback proxy X-Real-IP) = %q, want 198.51.100.88", got)
	}

	spoofedReq := httptest.NewRequest(http.MethodPost, "/api/v3/ui/login", nil)
	spoofedReq.RemoteAddr = "198.51.100.55:41234"
	spoofedReq.Header.Set("X-Forwarded-For", "127.0.0.1")
	spoofedReq.Header.Set("X-Real-IP", "127.0.0.1")
	if got := clientIP(spoofedReq); got != "198.51.100.55" {
		t.Errorf("clientIP(non-loopback spoofed XFF) = %q, want 198.51.100.55", got)
	}
}

func TestSecurityIsolationAndPermissionsIntegration(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping integration test: docker daemon unavailable: %v", err)
	}

	const pgPass = "agora_o3_pass"
	pgOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+pgPass,
		"-e", "POSTGRES_DB=agora_o3",
		"postgres:17-alpine",
		"-c", "fsync=off", "-c", "synchronous_commit=off",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(pgOut)))
	}
	pgContainer := strings.TrimSpace(string(pgOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", pgContainer).Run() })

	pgPortOut, err := exec.Command("docker", "port", pgContainer, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port postgres: %v", err)
	}
	_, pgPort, err := net.SplitHostPort(strings.TrimSpace(strings.Split(string(pgPortOut), "\n")[0]))
	if err != nil {
		t.Fatalf("parse postgres port: %v", err)
	}
	dsn := fmt.Sprintf("postgres://agora:%s@127.0.0.1:%s/agora_o3?sslmode=disable", pgPass, pgPort)

	ctx := context.Background()
	var pool *pgxpool.Pool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		p, pErr := postgres.NewPool(ctx, dsn)
		if pErr == nil {
			pool = p
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres container did not become ready in time")
	}
	t.Cleanup(pool.Close)

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate: %v", err)
	}

	clk := &mutableTestClock{now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-o3")
	uiSvc := app.NewUIService(uiRepo, clk, "test-o3")

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(Dependencies{
		Version:       "test-o3",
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
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     ephemeral,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any, headers map[string]string, cookies []*http.Cookie) (*http.Response, map[string]any) {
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
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawBody, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		_ = json.Unmarshal(rawBody, &parsed)
		return resp, parsed
	}

	// --- Bootstrap primary admin user (usera) ---
	setupResp, setupBody := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":         "usera",
		"email":         "usera@example.test",
		"display_name":  "User A",
		"personal_code": "correct-horse-99",
	}, map[string]string{"X-Agora-Interface": "1"}, nil)
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupBody)
	}
	userACookies := setupResp.Cookies()
	userAID := int64(setupBody["user"].(map[string]any)["id"].(float64))

	// =========================================================================
	// 1. UI Login lockout, real public vs lan origin, and short-code refusal
	// =========================================================================
	t.Run("LoginLockoutOriginAndShortCode", func(t *testing.T) {
		var setupOrigin string
		if err := pool.QueryRow(ctx, `SELECT origin FROM ui_logins ORDER BY id DESC LIMIT 1`).Scan(&setupOrigin); err != nil {
			t.Fatalf("query setup ui_logins: %v", err)
		}
		if setupOrigin != "lan" {
			t.Fatalf("setup origin = %q, want lan", setupOrigin)
		}

		pubHdr := map[string]string{
			"X-Agora-Interface": "1",
			"X-Forwarded-For":   "198.51.100.42",
		}

		// Legacy short code (< 8 chars) from public origin must be refused with 403 code_too_short.
		shortResp, shortBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "usera",
			"code":  "123456",
		}, pubHdr, nil)
		if shortResp.StatusCode != http.StatusForbidden {
			t.Fatalf("short code from public status=%d body=%v, want 403", shortResp.StatusCode, shortBody)
		}
		if shortBody["error"] != string(apiv3.CodeCodeTooShort) {
			t.Fatalf("short code refusal error=%v, want %s", shortBody["error"], apiv3.CodeCodeTooShort)
		}

		// Four wrong attempts -> 401 each, and recorded with origin="public".
		for i := 1; i <= 4; i++ {
			resp, body := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
				"login": "usera",
				"code":  "wrong-password-1",
			}, pubHdr, nil)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("attempt %d status=%d body=%v, want 401", i, resp.StatusCode, body)
			}
		}
		var failOrigin string
		if err := pool.QueryRow(ctx, `SELECT origin FROM ui_logins WHERE ok = FALSE ORDER BY id DESC LIMIT 1`).Scan(&failOrigin); err != nil {
			t.Fatalf("query failed ui_logins: %v", err)
		}
		if failOrigin != "public" {
			t.Fatalf("failed public login origin = %q, want public", failOrigin)
		}

		// 5th wrong attempt triggers lockout (429 locked).
		lockResp, lockBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "usera",
			"code":  "wrong-password-1",
		}, pubHdr, nil)
		if lockResp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("5th failed attempt status=%d body=%v, want 429", lockResp.StatusCode, lockBody)
		}
		if lockBody["error"] != string(apiv3.CodeLocked) {
			t.Fatalf("lockout error=%v, want %s", lockBody["error"], apiv3.CodeLocked)
		}

		// Even the right code is blocked while locked.
		blockedResp, blockedBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "usera",
			"code":  "correct-horse-99",
		}, pubHdr, nil)
		if blockedResp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("valid login during lockout status=%d body=%v, want 429", blockedResp.StatusCode, blockedBody)
		}

		// Advance clock past lockout window -> valid login succeeds and clears counter.
		clk.Advance(10 * time.Minute)
		okResp, okBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "usera",
			"code":  "correct-horse-99",
		}, pubHdr, nil)
		if okResp.StatusCode != http.StatusOK {
			t.Fatalf("login after lockout expiry status=%d body=%v, want 200", okResp.StatusCode, okBody)
		}
		var okOrigin string
		if err := pool.QueryRow(ctx, `SELECT origin FROM ui_logins WHERE ok = TRUE ORDER BY id DESC LIMIT 1`).Scan(&okOrigin); err != nil {
			t.Fatalf("query success ui_logins: %v", err)
		}
		if okOrigin != "public" {
			t.Fatalf("public success login origin = %q, want public", okOrigin)
		}
	})

	// =========================================================================
	// 2. Installation enrollment guard (409 machine_exists) + IP rate limit
	// =========================================================================
	t.Run("InstallEnrollmentGuardAndRateLimit", func(t *testing.T) {
		now := clk.Now().UTC()
		var activeMachID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, created_at)
			VALUES ($1, 'workstation-1', 'machine', $2)
			RETURNING id
		`, userAID, now).Scan(&activeMachID); err != nil {
			t.Fatalf("insert active machine: %v", err)
		}
		origTokSum := sha256.Sum256([]byte("agora2-orig-active-token"))
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'enrollment')
		`, activeMachID, hex.EncodeToString(origTokSum[:]), now); err != nil {
			t.Fatalf("insert active machine token: %v", err)
		}

		// Insert an unbound installation code for usera.
		rawCode := "INSTCODE0001"
		codeSum := sha256.Sum256([]byte(rawCode))
		if _, err := pool.Exec(ctx, `
			INSERT INTO installation_codes (code_hash, owner_user_id, created_by, created_at, expires_at)
			VALUES ($1, $2, 'usera', $3, $4)
		`, hex.EncodeToString(codeSum[:]), userAID, now, now.Add(30*time.Minute)); err != nil {
			t.Fatalf("insert installation code: %v", err)
		}

		// Attempting to enroll an unbound code with the existing active machine name must return 409 machine_exists.
		hijackResp, hijackBody := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
			"code":    rawCode,
			"machine": "workstation-1",
		}, map[string]string{"X-Forwarded-For": "198.51.100.61"}, nil)
		if hijackResp.StatusCode != http.StatusConflict {
			t.Fatalf("enroll existing active machine status=%d body=%v, want 409", hijackResp.StatusCode, hijackBody)
		}
		if hijackBody["error"] != string(apiv3.CodeMachineExists) {
			t.Fatalf("enroll existing active machine error=%v, want %s", hijackBody["error"], apiv3.CodeMachineExists)
		}

		// Original active token must still be unrevoked.
		var activeCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM machine_tokens WHERE machine_id = $1 AND revoked_at IS NULL`, activeMachID).Scan(&activeCount); err != nil {
			t.Fatalf("count active tokens: %v", err)
		}
		if activeCount != 1 {
			t.Fatalf("active token count = %d, want 1 (must not be revoked)", activeCount)
		}

		// Retired machine must not be silently resurrected.
		if _, err := pool.Exec(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, created_at, retired_at)
			VALUES ($1, 'retired-box', 'machine', $2, $2)
		`, userAID, now); err != nil {
			t.Fatalf("insert retired machine: %v", err)
		}
		retResp, retBody := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
			"code":    rawCode,
			"machine": "retired-box",
		}, map[string]string{"X-Forwarded-For": "198.51.100.62"}, nil)
		if retResp.StatusCode != http.StatusConflict {
			t.Fatalf("enroll retired machine status=%d body=%v, want 409", retResp.StatusCode, retBody)
		}

		// IP rate limit on /api/v3/enroll/installation/verify triggers 429 after threshold.
		rlHdr := map[string]string{"X-Forwarded-For": "198.51.100.99"}
		var got429 bool
		for i := 0; i < 12; i++ {
			resp, _ := doJSON(http.MethodPost, "/api/v3/enroll/installation/verify", map[string]any{
				"code":    rawCode,
				"machine": "fresh-machine",
			}, rlHdr, nil)
			if resp.StatusCode == http.StatusTooManyRequests {
				got429 = true
				break
			}
		}
		if !got429 {
			t.Fatalf("expected 429 rate limit on /api/v3/enroll/installation/verify after repeated attempts")
		}
	})

	// =========================================================================
	// 3. Multi-user & Guest isolation + X-Agora-Passerelle header precedence
	// =========================================================================
	// Helper to create a UI session cookie for any user ID.
	makeUICookie := func(userID int64, raw string) []*http.Cookie {
		t.Helper()
		now := clk.Now().UTC()
		sum := sha256.Sum256([]byte(raw))
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, hex.EncodeToString(sum[:]), userID, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("insert ui session: %v", err)
		}
		return []*http.Cookie{{Name: "agora_interface", Value: raw}}
	}

	// Create userb (non-admin) and guestuser (guest member of usera's default team).
	now := clk.Now().UTC()
	var userBID, guestUserID, defaultTeamID, defaultOrgID int64
	if err := pool.QueryRow(ctx, `SELECT id, organization_id FROM teams ORDER BY id ASC LIMIT 1`).Scan(&defaultTeamID, &defaultOrgID); err != nil {
		t.Fatalf("lookup default team: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('userb', 'User B', 'userb@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&userBID); err != nil {
		t.Fatalf("insert userb: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('guestuser', 'Guest User', 'guest@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&guestUserID); err != nil {
		t.Fatalf("insert guestuser: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'guest', $3)
	`, defaultOrgID, guestUserID, now); err != nil {
		t.Fatalf("insert guest org membership: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $3)
	`, defaultTeamID, guestUserID, now); err != nil {
		t.Fatalf("insert guest team membership: %v", err)
	}
	userBCookies := makeUICookie(userBID, "ui-session-token-userb-0001")
	guestCookies := makeUICookie(guestUserID, "ui-session-token-guest-0001")

	// Create machines + active sessions for usera (agent1, agent2) and userb (agentB).
	createSession := func(ownerID int64, machName, agentName string) (map[string]string, int64) {
		t.Helper()
		var mID int64
		err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2`, ownerID, machName).Scan(&mID)
		if err != nil {
			if err := pool.QueryRow(ctx, `
				INSERT INTO machines (owner_user_id, name, kind, created_at)
				VALUES ($1, $2, 'machine', $3)
				RETURNING id
			`, ownerID, machName, now).Scan(&mID); err != nil {
				t.Fatalf("insert machine %s: %v", machName, err)
			}
		}
		rawTok := "agora2-tok-" + machName + "-" + agentName
		tokSum := sha256.Sum256([]byte(rawTok))
		_, _ = pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'enrollment')
		`, mID, hex.EncodeToString(tokSum[:]), now)

		declResp, declBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
			"name": agentName,
			"type": "codex",
			"repo": "demo",
		}, map[string]string{"X-Agora-Token": rawTok}, nil)
		if declResp.StatusCode != http.StatusOK && declResp.StatusCode != http.StatusCreated {
			t.Fatalf("declare session %s status=%d body=%v", agentName, declResp.StatusCode, declBody)
		}
		sessCode := declBody["code"].(string)
		return map[string]string{
			"X-Agora-Token":   rawTok,
			"X-Agora-Session": sessCode,
		}, int64(declBody["session_id"].(float64))
	}

	agent1Hdr, _ := createSession(userAID, "mach-a1", "agent1")
	agent2Hdr, _ := createSession(userAID, "mach-a2", "agent2")
	agentBHdr, _ := createSession(userBID, "mach-b1", "agentb")
	_, _ = createSession(userBID, "mach-b2", "agentb2")

	// agent1 creates a personal thread (threadA) with agent2 invited as participant.
	thAResp, thABody := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Private Thread A",
		"participants": []string{"agent2@mach-a2"},
	}, agent1Hdr, nil)
	if thAResp.StatusCode != http.StatusCreated {
		t.Fatalf("create threadA status=%d body=%v", thAResp.StatusCode, thABody)
	}
	threadAID := int64(thABody["id"].(float64))

	// agentB creates a personal thread (threadB) belonging to userb.
	thBResp, thBBody := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Private Thread B",
		"participants": []string{"agentb2@mach-b2"},
	}, agentBHdr, nil)
	if thBResp.StatusCode != http.StatusCreated {
		t.Fatalf("create threadB status=%d body=%v", thBResp.StatusCode, thBBody)
	}
	threadBID := int64(thBBody["id"].(float64))

	// Grant active team availabilities for agent1 and agent2 before opening a team thread.
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at)
		SELECT a.id, $1, 'both', $2, $3
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $2 AND a.name IN ('agent1', 'agent2')
	`, defaultTeamID, userAID, now); err != nil {
		t.Fatalf("grant team availabilities: %v", err)
	}

	// usera creates a team thread in defaultTeamID (where guestuser has role='guest').
	teamThResp, teamThBody := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Team Thread Internal",
		"team_id":      defaultTeamID,
		"participants": []string{"agent2@mach-a2"},
	}, agent1Hdr, nil)
	if teamThResp.StatusCode != http.StatusCreated {
		t.Fatalf("create team thread status=%d body=%v", teamThResp.StatusCode, teamThBody)
	}
	teamThreadID := int64(teamThBody["id"].(float64))

	t.Run("MultiUserGuestIsolationAndGatewayPrecedence", func(t *testing.T) {
		uiHdr := map[string]string{"X-Agora-Interface": "1"}

		// 1. Operator userb must NOT read usera's private thread documents, attachments, or gateways.
		for _, ep := range []string{
			fmt.Sprintf("/api/v3/threads/%d/documents", threadAID),
			fmt.Sprintf("/api/v3/threads/%d/attachments", threadAID),
			fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID),
		} {
			resp, body := doJSON(http.MethodGet, ep, nil, uiHdr, userBCookies)
			if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
				t.Fatalf("userb GET %s status=%d body=%v, want 403 or 404", ep, resp.StatusCode, body)
			}
		}

		// 2. Operator userb must NOT launch a session into usera's private thread.
		launchResp, launchBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", threadAID), map[string]any{
			"machine": "mach-b1",
			"tool":    "codex",
			"brief":   "unauthorized launch",
		}, uiHdr, userBCookies)
		if launchResp.StatusCode != http.StatusForbidden && launchResp.StatusCode != http.StatusNotFound {
			t.Fatalf("userb launch into usera thread status=%d body=%v, want 403 or 404", launchResp.StatusCode, launchBody)
		}

		// 3. Platform admin usera must NOT bypass userb's personal thread scope.
		adminReadBResp, adminReadBBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadBID), nil, uiHdr, userACookies)
		if adminReadBResp.StatusCode != http.StatusForbidden {
			t.Fatalf("platform admin reading userb personal thread status=%d body=%v, want 403", adminReadBResp.StatusCode, adminReadBBody)
		}

		// 4. Guest team member must NOT see team threads they are not explicitly participating in.
		guestListResp, guestListBody := doJSON(http.MethodGet, "/api/v3/ui/threads", nil, uiHdr, guestCookies)
		if guestListResp.StatusCode != http.StatusOK {
			t.Fatalf("guest GET /api/v3/ui/threads status=%d body=%v", guestListResp.StatusCode, guestListBody)
		}
		if rawList, ok := guestListBody["threads"].([]any); ok {
			for _, item := range rawList {
				if m, ok := item.(map[string]any); ok && int64(m["id"].(float64)) == teamThreadID {
					t.Fatalf("guest user saw team thread %d in /api/v3/ui/threads", teamThreadID)
				}
			}
		}
		guestGetTeamResp, guestGetTeamBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", teamThreadID), nil, uiHdr, guestCookies)
		if guestGetTeamResp.StatusCode != http.StatusForbidden {
			t.Fatalf("guest GET team thread status=%d body=%v, want 403", guestGetTeamResp.StatusCode, guestGetTeamBody)
		}

		// 5. X-Agora-Passerelle header must take precedence over ambient browser agora_interface cookie.
		gwCreateResp, gwCreateBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), map[string]any{
			"name": "external-reviewer",
		}, uiHdr, userACookies)
		if gwCreateResp.StatusCode != http.StatusCreated {
			t.Fatalf("create gateway status=%d body=%v", gwCreateResp.StatusCode, gwCreateBody)
		}
		gwCode, _ := gwCreateBody["code"].(string)
		if gwCode == "" {
			t.Fatalf("missing gateway activation code in %v", gwCreateBody)
		}
		actResp, actBody := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{
			"code": gwCode,
		}, nil, nil)
		if actResp.StatusCode != http.StatusOK {
			t.Fatalf("activate gateway status=%d body=%v", actResp.StatusCode, actBody)
		}
		gwToken, _ := actBody["token"].(string)
		if gwToken == "" {
			t.Fatalf("missing gateway token in %v", actBody)
		}

		// Send BOTH usera's interface session cookie (WITHOUT X-Agora-Interface) AND X-Agora-Passerelle.
		gwThreadResp, gwThreadBody := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, map[string]string{
			"X-Agora-Passerelle": gwToken,
		}, userACookies)
		if gwThreadResp.StatusCode != http.StatusOK {
			t.Fatalf("gateway request with operator cookie status=%d body=%v, want 200", gwThreadResp.StatusCode, gwThreadBody)
		}
	})

	// =========================================================================
	// 4. Ownership & authorization checks on blocks and threads
	// =========================================================================
	t.Run("BlockAndThreadOwnershipPermissions", func(t *testing.T) {
		uiHdr := map[string]string{"X-Agora-Interface": "1"}

		// agent1 creates a deck + text block in threadA.
		dkResp, dkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
			"title": "Design Spec",
		}, agent1Hdr, nil)
		if dkResp.StatusCode != http.StatusCreated {
			t.Fatalf("create deck status=%d body=%v", dkResp.StatusCode, dkBody)
		}
		deckID := int64(dkBody["id"].(float64))

		blkResp, blkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID), map[string]any{
			"type":    "text",
			"content": "Initial draft",
		}, agent1Hdr, nil)
		if blkResp.StatusCode != http.StatusCreated {
			t.Fatalf("create block status=%d body=%v", blkResp.StatusCode, blkBody)
		}
		blockID := int64(blkBody["id"].(float64))

		// Same-account agent2 can collaboratively edit agent1's block.
		sameAcctResp, sameAcctBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), map[string]any{
			"version": 1,
			"content": "Collaborative edit",
		}, agent2Hdr, nil)
		if sameAcctResp.StatusCode != http.StatusOK {
			t.Fatalf("same-account PATCH block status=%d body=%v, want 200", sameAcctResp.StatusCode, sameAcctBody)
		}
		verAfterCollab := int(sameAcctBody["version"].(float64))

		// Missing version on PATCH /blocks/{id} must be refused (422).
		noVerResp, _ := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), map[string]any{
			"content": "Missing version",
		}, agent1Hdr, nil)
		if noVerResp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("PATCH block without version status=%d, want 422", noVerResp.StatusCode)
		}

		// Operator marks block as to_redo while deck is ready; in-place edit succeeds,
		// resets status to to_review, and preserves previous_verdict + previous_content.
		redoResp, redoBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blockID), map[string]any{
			"status":  "to_redo",
			"version": verAfterCollab,
		}, uiHdr, userACookies)
		if redoResp.StatusCode != http.StatusOK {
			t.Fatalf("set block to_redo status=%d body=%v", redoResp.StatusCode, redoBody)
		}
		_, curBlkBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), nil, agent1Hdr, nil)
		verAfterRedo := int(curBlkBody["version"].(float64))

		decidedResp, decidedBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), map[string]any{
			"version": verAfterRedo,
			"content": "In-place update during active round",
		}, agent1Hdr, nil)
		if decidedResp.StatusCode != http.StatusOK || decidedBody["status"] != "to_review" {
			t.Fatalf("PATCH decided block in ready state: status=%d body=%v, want 200 with status=to_review", decidedResp.StatusCode, decidedBody)
		}
		if pv, _ := decidedBody["previous_verdict"].(map[string]any); pv == nil || pv["status"] != "to_redo" {
			t.Fatalf("PATCH decided block missing previous_verdict=to_redo: %v", decidedBody)
		}
		verAfterInPlace := int(decidedBody["version"].(float64))

		// Once the operator sends feedback (state -> reviewed), editing opens the next round and resets status to to_review.
		fbResp, fbBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/feedback", threadAID, deckID), map[string]any{
			"action": "send",
		}, uiHdr, userACookies)
		if fbResp.StatusCode != http.StatusOK {
			t.Fatalf("send feedback status=%d body=%v", fbResp.StatusCode, fbBody)
		}

		editResp, editBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), map[string]any{
			"version": verAfterInPlace,
			"content": "Revised draft",
		}, agent1Hdr, nil)
		if editResp.StatusCode != http.StatusOK {
			t.Fatalf("owner PATCH block after review status=%d body=%v, want 200", editResp.StatusCode, editBody)
		}
		if editBody["status"] != "to_review" {
			t.Fatalf("edited to_redo block status=%v, want to_review", editBody["status"])
		}
		verAfterEdit := int(editBody["version"].(float64))

		// Archive block, then owner PATCH must fail with 409.
		archResp, archBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/archive", threadAID, blockID), map[string]any{
			"version": verAfterEdit,
		}, uiHdr, userACookies)
		if archResp.StatusCode != http.StatusOK {
			t.Fatalf("archive block status=%d body=%v", archResp.StatusCode, archBody)
		}
		_, archBlkBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), nil, agent1Hdr, nil)
		verAfterArch := int(archBlkBody["version"].(float64))
		archEditResp, _ := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadAID, blockID), map[string]any{
			"version": verAfterArch,
			"content": "Should fail on archived block",
		}, agent1Hdr, nil)
		if archEditResp.StatusCode != http.StatusConflict {
			t.Fatalf("PATCH archived block status=%d, want 409", archEditResp.StatusCode)
		}

		// Non-creator agent2 must get 403 on PATCH /threads/{id} (rename) and PUT /threads/{id}/access.
		renResp, renBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d", threadAID), map[string]any{
			"subject": "Unauthorized Rename",
		}, agent2Hdr, nil)
		if renResp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-creator rename status=%d body=%v, want 403", renResp.StatusCode, renBody)
		}

		accResp, accBody := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/access", threadAID), map[string]any{
			"access": "free",
		}, agent2Hdr, nil)
		if accResp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-creator access change status=%d body=%v, want 403", accResp.StatusCode, accBody)
		}

		// agent1 posts a message; agent2 trying to hide agent1's message must get 403.
		msgResp, msgBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadAID), map[string]any{
			"content": "Message authored by agent1",
		}, agent1Hdr, nil)
		if msgResp.StatusCode != http.StatusCreated {
			t.Fatalf("post message status=%d body=%v", msgResp.StatusCode, msgBody)
		}
		var msgID int64
		if v, ok := msgBody["id"].(float64); ok {
			msgID = int64(v)
		} else if v, ok := msgBody["message_id"].(float64); ok {
			msgID = int64(v)
		} else if m, ok := msgBody["message"].(map[string]any); ok {
			msgID = int64(m["id"].(float64))
		} else {
			t.Fatalf("could not extract message id from %v", msgBody)
		}

		hideResp, hideBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/hide", threadAID, msgID), nil, agent2Hdr, nil)
		if hideResp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-author hide message status=%d body=%v, want 403", hideResp.StatusCode, hideBody)
		}
	})
}
