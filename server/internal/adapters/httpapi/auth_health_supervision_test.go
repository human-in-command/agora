package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

type mutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *mutableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *mutableClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestAuthHealthSupervisionParityPostgres(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	clk := &mutableClock{now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, nil, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "0.2.0-test")

	router := NewRouter(Dependencies{
		Version:       "0.2.0-test",
		Clock:         clk,
		ReadyCheck:    pool.Ping,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Sessions:      sessionSvc,
		Ephemeral:     ephemeral,
		PasskeyRPID:   "agora.example.test",
		PasskeyOrigin: "https://agora.example.test",
	})

	// Seed platform admin via Setup endpoint.
	setupBody := `{"login":"admin","email":"admin@example.test","display_name":"Admin","organization_name":"Org","personal_code":"strong-admin-pass"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v3/ui/setup", strings.NewReader(setupBody))
	req.RemoteAddr = "127.0.0.1:40001"
	req.Header.Set("X-Agora-Interface", "1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	adminCookie := rec.Result().Cookies()[0]

	var adminID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'admin'`).Scan(&adminID); err != nil {
		t.Fatalf("lookup admin id: %v", err)
	}

	// Create a second non-admin user with a legacy short code.
	var user2ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('member', 'Member', 'member@example.test', false)
		RETURNING id
	`).Scan(&user2ID); err != nil {
		t.Fatalf("seed second user: %v", err)
	}
	salt := []byte("0123456789abcdef")
	dk, err := scrypt.Key([]byte("123456"), salt, 32768, 8, 1, 32)
	if err != nil {
		t.Fatalf("derive scrypt key: %v", err)
	}
	factorJSON, _ := json.Marshal(map[string]any{
		"alg":  "scrypt",
		"salt": base64.StdEncoding.EncodeToString(salt),
		"hash": base64.StdEncoding.EncodeToString(dk),
	})
	if err := authRepo.UpsertCodeAuthFactor(ctx, user2ID, factorJSON); err != nil {
		t.Fatalf("set legacy short code: %v", err)
	}

	// Login second user from LAN with legacy short code to get cookie.
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v3/ui/login", strings.NewReader(`{"login":"member","code":"123456"}`))
	loginReq.RemoteAddr = "127.0.0.1:40002"
	loginReq.Header.Set("X-Agora-Interface", "1")
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("member login status = %d: %s", loginRec.Code, loginRec.Body.String())
	}
	memberCookie := loginRec.Result().Cookies()[0]

	t.Run("onboarding guide is public plain text", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "https://agora.example.test/api/v3/onboarding", nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/onboarding = %d: %s", w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("unexpected content-type: %q", ct)
		}
		if !strings.Contains(w.Body.String(), "https://agora.example.test/api/v3/installer") {
			t.Fatalf("onboarding text missing installer URL: %s", w.Body.String())
		}
	})

	t.Run("capabilities returns structured catalog", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/v3/capabilities", nil)
		r.RemoteAddr = "127.0.0.1:40003"
		r.Header.Set("X-Agora-Interface", "1")
		r.AddCookie(adminCookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/capabilities = %d: %s", w.Code, w.Body.String())
		}
		var payload struct {
			Version      int `json:"version"`
			Contract     int `json:"contract"`
			Capabilities []struct {
				ID     string `json:"id"`
				Label  string `json:"label"`
				Level  string `json:"level"`
				Scope  string `json:"scope"`
				Method string `json:"method"`
			} `json:"capabilities"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode capabilities: %v", err)
		}
		if payload.Version != 2 || payload.Contract != 1 || len(payload.Capabilities) < 16 {
			t.Fatalf("unexpected capabilities catalog: version=%d contract=%d count=%d", payload.Version, payload.Contract, len(payload.Capabilities))
		}
		first := payload.Capabilities[0]
		if first.ID == "" || first.Label == "" || first.Level == "" || first.Scope == "" || first.Method == "" {
			t.Fatalf("incomplete capability entry: %+v", first)
		}
	})

	t.Run("health write probe caching and deep operator guard", func(t *testing.T) {
		// Anonymous shallow health probe executes real DB write and cleans up.
		r1 := httptest.NewRequest(http.MethodGet, "/api/v3/health", nil)
		w1 := httptest.NewRecorder()
		router.ServeHTTP(w1, r1)
		if w1.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/health = %d: %s", w1.Code, w1.Body.String())
		}
		var h1 struct {
			Status         string `json:"status"`
			CanWrite       bool   `json:"can_write"`
			WriteCheckedAt string `json:"write_checked_at"`
		}
		if err := json.Unmarshal(w1.Body.Bytes(), &h1); err != nil {
			t.Fatalf("decode health: %v", err)
		}
		if h1.Status != "ok" || !h1.CanWrite || h1.WriteCheckedAt == "" {
			t.Fatalf("unexpected health response: %+v", h1)
		}
		var probeRows int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM auth_refusals WHERE reason = 'probe' AND subject = 'agora-selftest'`).Scan(&probeRows); err != nil {
			t.Fatalf("count probe rows: %v", err)
		}
		if probeRows != 0 {
			t.Fatalf("expected 0 leftover probe rows, got %d", probeRows)
		}

		// Within 60s cache TTL, write_checked_at remains cached.
		clk.Advance(10 * time.Second)
		w2 := httptest.NewRecorder()
		router.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v3/health", nil))
		var h2 struct {
			WriteCheckedAt string `json:"write_checked_at"`
		}
		_ = json.Unmarshal(w2.Body.Bytes(), &h2)
		if h2.WriteCheckedAt != h1.WriteCheckedAt {
			t.Fatalf("expected cached write_checked_at %q, got %q", h1.WriteCheckedAt, h2.WriteCheckedAt)
		}

		// Anonymous ?deep=true is rejected with 401.
		wDeepAnon := httptest.NewRecorder()
		router.ServeHTTP(wDeepAnon, httptest.NewRequest(http.MethodGet, "/api/v3/health?deep=true", nil))
		if wDeepAnon.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous ?deep=true = %d, want 401", wDeepAnon.Code)
		}

		// Non-admin ?deep=true is rejected with 403.
		rDeepMember := httptest.NewRequest(http.MethodGet, "/api/v3/health?deep=true", nil)
		rDeepMember.RemoteAddr = "127.0.0.1:40004"
		rDeepMember.Header.Set("X-Agora-Interface", "1")
		rDeepMember.AddCookie(memberCookie)
		wDeepMember := httptest.NewRecorder()
		router.ServeHTTP(wDeepMember, rDeepMember)
		if wDeepMember.Code != http.StatusForbidden {
			t.Fatalf("non-admin ?deep=true = %d, want 403", wDeepMember.Code)
		}

		// Admin ?deep=true succeeds and refreshes write_checked_at immediately.
		rDeepAdmin := httptest.NewRequest(http.MethodGet, "/api/v3/health?deep=true", nil)
		rDeepAdmin.RemoteAddr = "127.0.0.1:40004"
		rDeepAdmin.Header.Set("X-Agora-Interface", "1")
		rDeepAdmin.AddCookie(adminCookie)
		wDeepAdmin := httptest.NewRecorder()
		router.ServeHTTP(wDeepAdmin, rDeepAdmin)
		if wDeepAdmin.Code != http.StatusOK {
			t.Fatalf("admin ?deep=true = %d: %s", wDeepAdmin.Code, wDeepAdmin.Body.String())
		}
		var h3 struct {
			WriteCheckedAt string `json:"write_checked_at"`
		}
		_ = json.Unmarshal(wDeepAdmin.Body.Bytes(), &h3)
		if h3.WriteCheckedAt == h1.WriteCheckedAt {
			t.Fatalf("expected deep probe to bypass 60s cache and refresh write_checked_at")
		}
	})

	t.Run("ui session reports short_code and real locked_for_s", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
		r.RemoteAddr = "127.0.0.1:40005"
		r.AddCookie(memberCookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/session = %d: %s", w.Code, w.Body.String())
		}
		var sessResp struct {
			LockedForS int `json:"locked_for_s"`
			User       struct {
				ShortCode bool `json:"short_code"`
			} `json:"user"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &sessResp); err != nil {
			t.Fatalf("decode ui session: %v", err)
		}
		if !sessResp.User.ShortCode {
			t.Fatalf("expected short_code=true for legacy short-code session")
		}
		if sessResp.LockedForS != 0 {
			t.Fatalf("expected locked_for_s=0 before failures, got %d", sessResp.LockedForS)
		}

		// Trigger login lockout from a dedicated IP and verify locked_for_s > 0.
		lockIP := "198.51.100.77:5555"
		for i := 0; i < 6; i++ {
			lr := httptest.NewRequest(http.MethodPost, "/api/v3/ui/login", strings.NewReader(`{"login":"admin","code":"wrong-pass-123"}`))
			lr.RemoteAddr = lockIP
			lr.Header.Set("X-Agora-Interface", "1")
			lw := httptest.NewRecorder()
			router.ServeHTTP(lw, lr)
		}
		sr := httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
		sr.RemoteAddr = lockIP
		sw := httptest.NewRecorder()
		router.ServeHTTP(sw, sr)
		var lockedResp struct {
			LockedForS int `json:"locked_for_s"`
		}
		_ = json.Unmarshal(sw.Body.Bytes(), &lockedResp)
		if lockedResp.LockedForS <= 0 {
			t.Fatalf("expected locked_for_s > 0 for locked IP, got %d", lockedResp.LockedForS)
		}
	})

	t.Run("passkey login verify rate limit and ui_logins audit", func(t *testing.T) {
		pkIP := "198.51.100.88:6000"
		var got429 bool
		for i := 0; i < 7; i++ {
			pr := httptest.NewRequest(http.MethodPost, "https://agora.example.test/api/v3/ui/login/passkey/verify",
				strings.NewReader(`{"ceremony":"invalid-ceremony","credential":{"id":"unknown"}}`))
			pr.RemoteAddr = pkIP
			pr.Header.Set("X-Forwarded-Proto", "https")
			pw := httptest.NewRecorder()
			router.ServeHTTP(pw, pr)
			if pw.Code == http.StatusTooManyRequests {
				got429 = true
				break
			}
		}
		if !got429 {
			t.Fatalf("expected 429 lockout on repeated passkey login failures")
		}
		var logged int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM ui_logins WHERE ip = '198.51.100.88' AND ok = false AND method = 'passkey'
		`).Scan(&logged); err != nil {
			t.Fatalf("count passkey ui_logins: %v", err)
		}
		if logged == 0 {
			t.Fatalf("expected failed passkey attempts to be recorded in ui_logins")
		}
	})

	t.Run("VerifyUserCode rejects short code off-LAN and locks out brute force", func(t *testing.T) {
		// Short code from public IP is rejected with 403 code_too_short.
		err := authSvc.VerifyUserCode(ctx, user2ID, "member", "123456", "203.0.113.10", "TestAgent")
		if err == nil || !strings.Contains(err.Error(), "too short") {
			t.Fatalf("expected short-code refusal from public IP, got %v", err)
		}

		// Repeated wrong codes trigger 429 lockout.
		bruteIP := "203.0.113.11"
		var locked bool
		for i := 0; i < 7; i++ {
			err = authSvc.VerifyUserCode(ctx, adminID, "admin", "wrong-code-long", bruteIP, "TestAgent")
			if err != nil && strings.Contains(err.Error(), "locked") {
				locked = true
				break
			}
		}
		if !locked {
			t.Fatalf("expected VerifyUserCode lockout after repeated failures")
		}
	})

	t.Run("IP rate limits on enroll token and ui setup", func(t *testing.T) {
		enrollIP := "198.51.100.91:7000"
		var enroll429 bool
		for i := 0; i < enrollTokenIPRateLimit+2; i++ {
			er := httptest.NewRequest(http.MethodPost, "/api/v3/enroll/token", strings.NewReader(`{"device_code":"missing"}`))
			er.RemoteAddr = enrollIP
			ew := httptest.NewRecorder()
			router.ServeHTTP(ew, er)
			if ew.Code == http.StatusTooManyRequests {
				enroll429 = true
				break
			}
		}
		if !enroll429 {
			t.Fatalf("expected 429 on POST /api/v3/enroll/token flood")
		}

		setupIP := "198.51.100.92:7001"
		var setup429 bool
		for i := 0; i < setupIPRateLimitMax+2; i++ {
			sr := httptest.NewRequest(http.MethodPost, "/api/v3/ui/setup", bytes.NewBufferString(setupBody))
			sr.RemoteAddr = setupIP
			sr.Header.Set("X-Agora-Interface", "1")
			sw := httptest.NewRecorder()
			router.ServeHTTP(sw, sr)
			if sw.Code == http.StatusTooManyRequests {
				setup429 = true
				break
			}
		}
		if !setup429 {
			t.Fatalf("expected 429 on POST /api/v3/ui/setup flood")
		}
	})

	t.Run("admin refusals and write-refusals endpoints", func(t *testing.T) {
		_, err := pool.Exec(ctx, `
			INSERT INTO auth_refusals (reason, subject, source_ip, first_at, last_at, count)
			VALUES ('bad_token', 'box-a', '203.0.113.55', $1, $1, 3)
		`, clk.Now())
		if err != nil {
			t.Fatalf("seed auth_refusals: %v", err)
		}
		_, err = pool.Exec(ctx, `
			INSERT INTO write_refusals (at, thread_id, operation, status, code, user_agent)
			VALUES ($1, 999, 'message', 409, 'unread_messages', 'agora-cli')
		`, clk.Now())
		if err != nil {
			t.Fatalf("seed write_refusals: %v", err)
		}

		// Non-admin gets 403.
		rNonAdmin := httptest.NewRequest(http.MethodGet, "/api/v3/admin/refusals", nil)
		rNonAdmin.RemoteAddr = "127.0.0.1:40006"
		rNonAdmin.Header.Set("X-Agora-Interface", "1")
		rNonAdmin.AddCookie(memberCookie)
		wNonAdmin := httptest.NewRecorder()
		router.ServeHTTP(wNonAdmin, rNonAdmin)
		if wNonAdmin.Code != http.StatusForbidden {
			t.Fatalf("non-admin /admin/refusals = %d, want 403", wNonAdmin.Code)
		}

		// Admin gets seeded auth_refusals.
		rAdmin := httptest.NewRequest(http.MethodGet, "/api/v3/admin/refusals?limit=10", nil)
		rAdmin.RemoteAddr = "127.0.0.1:40006"
		rAdmin.Header.Set("X-Agora-Interface", "1")
		rAdmin.AddCookie(adminCookie)
		wAdmin := httptest.NewRecorder()
		router.ServeHTTP(wAdmin, rAdmin)
		if wAdmin.Code != http.StatusOK || !strings.Contains(wAdmin.Body.String(), `"bad_token"`) {
			t.Fatalf("admin /admin/refusals = %d: %s", wAdmin.Code, wAdmin.Body.String())
		}

		// Admin write-refusals with code filter.
		rWR := httptest.NewRequest(http.MethodGet, "/api/v3/admin/write-refusals?code=unread_messages", nil)
		rWR.RemoteAddr = "127.0.0.1:40006"
		rWR.Header.Set("X-Agora-Interface", "1")
		rWR.AddCookie(adminCookie)
		wWR := httptest.NewRecorder()
		router.ServeHTTP(wWR, rWR)
		if wWR.Code != http.StatusOK || !strings.Contains(wWR.Body.String(), `"unread_messages"`) {
			t.Fatalf("admin /admin/write-refusals = %d: %s", wWR.Code, wWR.Body.String())
		}

		// Invalid since parameter returns 422.
		rBadSince := httptest.NewRequest(http.MethodGet, "/api/v3/admin/write-refusals?since=not-a-date", nil)
		rBadSince.RemoteAddr = "127.0.0.1:40006"
		rBadSince.Header.Set("X-Agora-Interface", "1")
		rBadSince.AddCookie(adminCookie)
		wBadSince := httptest.NewRecorder()
		router.ServeHTTP(wBadSince, rBadSince)
		if wBadSince.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid since = %d, want 422", wBadSince.Code)
		}
	})

	t.Run("session capabilities sealed even from platform_admin and ui_repo repo priority", func(t *testing.T) {
		var m2ID, a2ID, s2ID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (name, kind, owner_user_id) VALUES ('member-box', 'machine', $1) RETURNING id
		`, user2ID).Scan(&m2ID); err != nil {
			t.Fatalf("seed member machine: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, name, agent_type, repo)
			VALUES ($1, 'claude', 'claude', 'legacy-repo')
			RETURNING id
		`, m2ID).Scan(&a2ID); err != nil {
			t.Fatalf("seed generic agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, repo_root, cwd)
			VALUES ($1, 'mbr01', 'claude', 'push', $2, $2, '/home/user/work/real-repo', '/home/user/work/real-repo/sub')
			RETURNING id
		`, a2ID, clk.Now()).Scan(&s2ID); err != nil {
			t.Fatalf("seed member session: %v", err)
		}

		// Platform admin querying member's private session capabilities must get 404.
		rCap := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/capabilities", s2ID), nil)
		rCap.RemoteAddr = "127.0.0.1:40007"
		rCap.Header.Set("X-Agora-Interface", "1")
		rCap.AddCookie(adminCookie)
		wCap := httptest.NewRecorder()
		router.ServeHTTP(wCap, rCap)
		if wCap.Code != http.StatusNotFound {
			t.Fatalf("platform_admin on another user's session capabilities = %d, want 404: %s", wCap.Code, wCap.Body.String())
		}

		// Verify ui_repo.GetNetworkGraph resolves repo_root basename ('real-repo') for generic agent.
		graph, err := uiRepo.GetNetworkGraph(ctx, user2ID, clk.Now().Add(-24*time.Hour), clk.Now().Add(-5*time.Minute))
		if err != nil {
			t.Fatalf("GetNetworkGraph: %v", err)
		}
		if len(graph.Sessions) != 1 || graph.Sessions[0].Repo != "real-repo" {
			t.Fatalf("expected resolved repo 'real-repo', got %+v", graph.Sessions)
		}
	})

	t.Run("silent sessions parity and ui usage scoped spawn scan", func(t *testing.T) {
		now := clk.Now()
		var mAdminID, aAgentID, aHumanID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (name, kind, owner_user_id) VALUES ('admin-box', 'machine', $1) RETURNING id
		`, adminID).Scan(&mAdminID); err != nil {
			t.Fatalf("seed admin machine: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, name, agent_type, repo) VALUES ($1, 'worker', 'claude', 'agora') RETURNING id
		`, mAdminID).Scan(&aAgentID); err != nil {
			t.Fatalf("seed worker agent: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, name, agent_type, repo, user_id) VALUES ($1, 'human-op', 'human', 'home', $2) RETURNING id
		`, mAdminID, adminID).Scan(&aHumanID); err != nil {
			t.Fatalf("seed human agent: %v", err)
		}

		var tOldID, tNewID, tHumanSpokeID int64
		if err := pool.QueryRow(ctx, `INSERT INTO threads (subject, state, created_by, scope, owner_user_id) VALUES ('Older silent thread', 'open', $1, 'personal', $2) RETURNING id`, aHumanID, adminID).Scan(&tOldID); err != nil {
			t.Fatalf("seed tOldID: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO threads (subject, state, created_by, scope, owner_user_id) VALUES ('Newer silent thread', 'open', $1, 'personal', $2) RETURNING id`, aHumanID, adminID).Scan(&tNewID); err != nil {
			t.Fatalf("seed tNewID: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO threads (subject, state, created_by, scope, owner_user_id) VALUES ('Human just spoke', 'open', $1, 'personal', $2) RETURNING id`, aHumanID, adminID).Scan(&tHumanSpokeID); err != nil {
			t.Fatalf("seed tHumanSpokeID: %v", err)
		}

		// sSilentOld: started 90m ago -> silent 90m
		// sSilentNew: started 50m ago -> silent 50m
		// sPaused: started 120m ago, push_paused_at set -> excluded
		// sWaitingHuman: started 120m ago, open request to human -> excluded
		// sHumanSpoke: started 120m ago, human spoke 5m ago -> NOT silent (5m < 30m)
		var sSilentOld, sSilentNew, sPaused, sWaitingHuman, sHumanSpoke int64
		if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'old01', 'claude', 'push', $2, $3) RETURNING id`, aAgentID, now.Add(-90*time.Minute), now).Scan(&sSilentOld); err != nil {
			t.Fatalf("seed sSilentOld: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'new01', 'claude', 'push', $2, $3) RETURNING id`, aAgentID, now.Add(-50*time.Minute), now).Scan(&sSilentNew); err != nil {
			t.Fatalf("seed sSilentNew: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, push_paused_at) VALUES ($1, 'pau01', 'claude', 'push', $2, $3, $3) RETURNING id`, aAgentID, now.Add(-120*time.Minute), now).Scan(&sPaused); err != nil {
			t.Fatalf("seed sPaused: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'wai01', 'claude', 'push', $2, $3) RETURNING id`, aAgentID, now.Add(-120*time.Minute), now).Scan(&sWaitingHuman); err != nil {
			t.Fatalf("seed sWaitingHuman: %v", err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'hum01', 'claude', 'push', $2, $3) RETURNING id`, aAgentID, now.Add(-120*time.Minute), now).Scan(&sHumanSpoke); err != nil {
			t.Fatalf("seed sHumanSpoke: %v", err)
		}

		// Join sessions to threads at their start times.
		for _, j := range []struct {
			tid, sid int64
			at       time.Time
		}{
			{tOldID, sSilentOld, now.Add(-90 * time.Minute)},
			{tNewID, sSilentNew, now.Add(-50 * time.Minute)},
			{tNewID, sPaused, now.Add(-120 * time.Minute)},
			{tNewID, sWaitingHuman, now.Add(-120 * time.Minute)},
			{tHumanSpokeID, sHumanSpoke, now.Add(-120 * time.Minute)},
		} {
			if _, err := pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at) VALUES ($1, $2, $3, 'member', $4)`, j.tid, aAgentID, j.sid, j.at); err != nil {
				t.Fatalf("seed participant (%d,%d): %v", j.tid, j.sid, err)
			}
		}

		// Open request from sWaitingHuman to human.
		var reqMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, author_agent, author_session, kind, content, created_at)
			VALUES ($1, $2, $3, $4, 'request', 'Need human decision', $5)
			RETURNING id
		`, tNewID, adminID, aAgentID, sWaitingHuman, now.Add(-100*time.Minute)).Scan(&reqMsgID); err != nil {
			t.Fatalf("seed request msg: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO request_statuses (message_id, agent_id) VALUES ($1, $2)`, reqMsgID, aHumanID); err != nil {
			t.Fatalf("seed request_statuses: %v", err)
		}

		// Human spoke 5m ago in tHumanSpokeID.
		if _, err := pool.Exec(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, author_agent, kind, content, created_at)
			VALUES ($1, $2, $3, 'message', 'Just asked you something', $4)
		`, tHumanSpokeID, adminID, aHumanID, now.Add(-5*time.Minute)); err != nil {
			t.Fatalf("seed human msg: %v", err)
		}

		// Mark sSilentOld as busy/in_turn in ephemeral store.
		inTurn := true
		_ = ephemeral.UpsertPresence(ctx, ports.SessionPresence{
			SessionID:  sSilentOld,
			LastSeenAt: now,
			PulseState: "alive_busy",
			Presence:   "busy",
			InTurn:     &inTurn,
		}, 10*time.Minute)

		rSilent := httptest.NewRequest(http.MethodGet, "/api/v3/ui/silent-sessions?threshold_min=30", nil)
		rSilent.RemoteAddr = "127.0.0.1:40008"
		rSilent.Header.Set("X-Agora-Interface", "1")
		rSilent.AddCookie(adminCookie)
		wSilent := httptest.NewRecorder()
		router.ServeHTTP(wSilent, rSilent)
		if wSilent.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/silent-sessions = %d: %s", wSilent.Code, wSilent.Body.String())
		}
		var silentResp struct {
			Sessions int `json:"sessions"`
			Threads  []struct {
				ThreadID int64 `json:"thread_id"`
				Sessions []struct {
					SessionID int64   `json:"session_id"`
					SilentMin int     `json:"silent_min"`
					InTurn    bool    `json:"in_turn"`
					Presence  *string `json:"presence"`
				} `json:"sessions"`
			} `json:"threads"`
		}
		if err := json.Unmarshal(wSilent.Body.Bytes(), &silentResp); err != nil {
			t.Fatalf("decode silent sessions: %v", err)
		}
		if silentResp.Sessions != 2 || len(silentResp.Threads) != 2 {
			t.Fatalf("expected 2 silent sessions in 2 threads, got %+v", silentResp)
		}
		// Sorted most silent first: tOldID (90m) before tNewID (50m).
		if silentResp.Threads[0].ThreadID != tOldID || silentResp.Threads[1].ThreadID != tNewID {
			t.Fatalf("expected most silent thread first (%d then %d), got %+v", tOldID, tNewID, silentResp.Threads)
		}
		firstSess := silentResp.Threads[0].Sessions[0]
		if !firstSess.InTurn || firstSess.Presence == nil || *firstSess.Presence != "busy" {
			t.Fatalf("expected in_turn=true and presence=busy, got %+v", firstSess)
		}

		// Test /api/v3/ui/usage scoped spawn action attribution.
		_, err = pool.Exec(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, origin_thread_id, depth, state, result)
			VALUES ('agora/host.session.spawn', $1, 'agent', 'coord@admin-box', $2, 1, 'done', $3::jsonb)
		`, sSilentOld, tOldID, fmt.Sprintf(`{"session_id":%d}`, sSilentOld))
		if err != nil {
			t.Fatalf("seed spawn action: %v", err)
		}
		rUsage := httptest.NewRequest(http.MethodGet, "/api/v3/ui/usage?days=7", nil)
		rUsage.RemoteAddr = "127.0.0.1:40008"
		rUsage.Header.Set("X-Agora-Interface", "1")
		rUsage.AddCookie(adminCookie)
		wUsage := httptest.NewRecorder()
		router.ServeHTTP(wUsage, rUsage)
		if wUsage.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/usage = %d: %s", wUsage.Code, wUsage.Body.String())
		}
		if !strings.Contains(wUsage.Body.String(), `"coord"`) {
			t.Fatalf("expected launcher 'coord' in /api/v3/ui/usage response: %s", wUsage.Body.String())
		}
	})
}
