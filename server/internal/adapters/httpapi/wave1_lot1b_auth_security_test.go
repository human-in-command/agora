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
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/testpg"
	"agora/shared/apiv3"
)

func TestWave1Lot1B_EffectivePasskeyOriginFallback(t *testing.T) {
	t.Run("configured origin wins over client Origin header", func(t *testing.T) {
		rt := &Router{deps: Dependencies{
			PasskeyRPID:   "agora.example.com",
			PasskeyOrigin: "https://agora.example.com",
		}}
		req := httptest.NewRequest(http.MethodPost, "https://agora.example.com/api/v3/ui/passkeys/register", nil)
		req.Header.Set("Origin", "https://evil.example")
		if got := rt.effectivePasskeyOrigin(req); got != "https://agora.example.com" {
			t.Fatalf("effectivePasskeyOrigin = %q, want %q", got, "https://agora.example.com")
		}
	})

	t.Run("empty PasskeyOrigin derives https from RPID and ignores client Origin header", func(t *testing.T) {
		rt := &Router{deps: Dependencies{
			PasskeyRPID: "agora.example.com",
		}}
		req := httptest.NewRequest(http.MethodPost, "http://agora.example.com/api/v3/ui/passkeys/register", nil)
		req.Header.Set("Origin", "https://attacker.invalid")
		if got := rt.effectivePasskeyOrigin(req); got != "https://agora.example.com" {
			t.Fatalf("effectivePasskeyOrigin = %q, want %q", got, "https://agora.example.com")
		}
	})

	t.Run("empty PasskeyOrigin and RPID derives https from request host and ignores Origin", func(t *testing.T) {
		rt := &Router{deps: Dependencies{}}
		req := httptest.NewRequest(http.MethodPost, "http://portal.internal:8443/api/v3/ui/passkeys/register", nil)
		req.Header.Set("Origin", "https://evil.invalid")
		if got := rt.effectivePasskeyOrigin(req); got != "https://portal.internal" {
			t.Fatalf("effectivePasskeyOrigin = %q, want %q", got, "https://portal.internal")
		}
	})
}

func TestWave1Lot1B_ValidateSelfRevokeGuards(t *testing.T) {
	machineActor := domain.Actor{
		Kind:        domain.ActorMachine,
		MachineID:   42,
		MachineName: "workstation-1",
	}

	if err := app.ValidateSelfRevoke(machineActor, "machine", false, false); err != nil {
		t.Fatalf("expected standard machine token to be allowed, got: %v", err)
	}
	if err := app.ValidateSelfRevoke(machineActor, "application", false, false); err == nil {
		t.Fatalf("expected application token to be rejected")
	}
	if err := app.ValidateSelfRevoke(machineActor, "machine", true, false); err == nil {
		t.Fatalf("expected operator machine flag to be rejected")
	}
	if err := app.ValidateSelfRevoke(machineActor, "machine", false, true); err == nil {
		t.Fatalf("expected interface machine flag to be rejected")
	}
	opActor := machineActor
	opActor.MachineIsOperator = true
	if err := app.ValidateSelfRevoke(opActor, "machine", false, false); err == nil {
		t.Fatalf("expected actor.MachineIsOperator to be rejected")
	}
	uiActor := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        1,
		PlatformAdmin: true,
	}
	if err := app.ValidateSelfRevoke(uiActor, "machine", false, false); err == nil {
		t.Fatalf("expected UI operator actor to be rejected")
	}
}

func TestWave1Lot1B_AuthAndSecurityIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	clk := &mutableTestClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	authSvc.SetEphemeralStore(ephemeral)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-w1-1b")
	uiSvc := app.NewUIService(uiRepo, clk, "test-w1-1b")

	logBuf := &syncedLogBuffer{}
	logger := slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	router := NewRouter(Dependencies{
		Version:       "test-w1-1b",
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
		PasskeyRPID:   "agora.example.com",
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
		out := map[string]any{}
		if len(bytes.TrimSpace(rawBody)) > 0 {
			_ = json.Unmarshal(rawBody, &out)
		}
		return resp, out
	}

	// Bootstrap platform admin user "adminuser" with email "admin@example.com".
	setupResp, setupBody := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":         "adminuser",
		"email":         "admin@example.com",
		"display_name":  "Admin User",
		"personal_code": "super-secret-code-1234",
	}, map[string]string{"X-Agora-Interface": "1"}, nil)
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupBody)
	}
	adminCookies := setupResp.Cookies()
	adminUserID := int64(setupBody["user"].(map[string]any)["id"].(float64))

	// Create a second non-admin user "memberuser" with a UI session cookie.
	memberUser, err := authRepo.CreateUser(ctx, domain.User{
		Login:         "memberuser",
		DisplayName:   "Member User",
		Email:         "member@example.com",
		PlatformAdmin: false,
		State:         "active",
	})
	if err != nil {
		t.Fatalf("create member user: %v", err)
	}
	memberLoginRes, err := authSvc.IssueUISession(ctx, memberUser, "127.0.0.1", "test-agent", "code")
	if err != nil {
		t.Fatalf("issue member ui session: %v", err)
	}
	memberCookies := []*http.Cookie{{Name: "agora_interface", Value: memberLoginRes.CookieToken}}

	// Helper to enroll a machine and return (token, machineID).
	enrollMachine := func(name, account, kind string, replace bool) (string, int64) {
		t.Helper()
		eResp, eBody := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": name,
			"account": account,
			"kind":    kind,
		}, nil, nil)
		if eResp.StatusCode != http.StatusCreated {
			t.Fatalf("enroll %s status=%d body=%v", name, eResp.StatusCode, eBody)
		}
		userCode := eBody["user_code"].(string)
		deviceCode := eBody["device_code"].(string)
		aResp, aBody := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", map[string]any{
			"replace": replace,
		}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if aResp.StatusCode != http.StatusOK {
			t.Fatalf("approve %s status=%d body=%v", name, aResp.StatusCode, aBody)
		}
		tResp, tBody := doJSON(http.MethodPost, "/api/v3/enroll/token", map[string]any{
			"device_code": deviceCode,
		}, nil, nil)
		if tResp.StatusCode != http.StatusOK {
			t.Fatalf("exchange %s status=%d body=%v", name, tResp.StatusCode, tBody)
		}
		tok := tBody["token"].(string)
		var mID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2`, adminUserID, name).Scan(&mID); err != nil {
			t.Fatalf("lookup machine %s: %v", name, err)
		}
		return tok, mID
	}

	// Helper to declare an open session on a machine and return sessionID.
	openSession := func(t *testing.T, machineToken, agentName string) int64 {
		t.Helper()
		sResp, sBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
			"agent_type": "claude-code",
			"name":       agentName,
			"adapter":    "cli",
			"wake_mode":  "poll",
		}, map[string]string{"X-Agora-Token": machineToken}, nil)
		if sResp.StatusCode != http.StatusOK && sResp.StatusCode != http.StatusCreated {
			t.Fatalf("declare session %s status=%d body=%v", agentName, sResp.StatusCode, sBody)
		}
		return int64(sBody["session_id"].(float64))
	}

	// --- 1A. Admin Enrollments Auth ---
	t.Run("admin enrollments requires platform admin", func(t *testing.T) {
		// Create a pending enrollment so the list is non-empty.
		eResp, _ := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": "pending-box",
			"account": "adminuser",
			"kind":    "machine",
		}, nil, nil)
		if eResp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201 creating pending enrollment, got %d", eResp.StatusCode)
		}

		// Anonymous caller -> 401.
		anonResp, _ := doJSON(http.MethodGet, "/api/v3/admin/enrollments", nil, nil, nil)
		if anonResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous GET /api/v3/admin/enrollments status=%d, want 401", anonResp.StatusCode)
		}

		// Non-admin UI user -> 403 not_platform_admin.
		memResp, memBody := doJSON(http.MethodGet, "/api/v3/admin/enrollments", nil, map[string]string{"X-Agora-Interface": "1"}, memberCookies)
		if memResp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin GET /api/v3/admin/enrollments status=%d body=%v, want 403", memResp.StatusCode, memBody)
		}
		if memBody["error"] != string(apiv3.CodeNotPlatformAdmin) {
			t.Fatalf("non-admin error=%v, want %q", memBody["error"], apiv3.CodeNotPlatformAdmin)
		}

		// Platform admin -> 200.
		admResp, admBody := doJSON(http.MethodGet, "/api/v3/admin/enrollments", nil, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if admResp.StatusCode != http.StatusOK {
			t.Fatalf("admin GET /api/v3/admin/enrollments status=%d body=%v, want 200", admResp.StatusCode, admBody)
		}
		items, _ := admBody["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("expected at least 1 pending enrollment for admin, got 0")
		}
	})

	// --- 1B. Enrollment Approval Owner, Kind, and Replace Guards ---
	t.Run("enrollment approval guards owner kind and replace", func(t *testing.T) {
		// Foreign account approval must be rejected with 409 not_same_account.
		forResp, forBody := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": "member-laptop",
			"account": "memberuser",
			"kind":    "machine",
		}, nil, nil)
		if forResp.StatusCode != http.StatusCreated {
			t.Fatalf("enroll member-laptop status=%d body=%v", forResp.StatusCode, forBody)
		}
		forCode := forBody["user_code"].(string)
		badOwnerResp, badOwnerBody := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+forCode+"/approve", map[string]any{}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if badOwnerResp.StatusCode != http.StatusConflict || badOwnerBody["error"] != string(apiv3.CodeNotSameAccount) {
			t.Fatalf("foreign owner approve status=%d body=%v, want 409 %s", badOwnerResp.StatusCode, badOwnerBody, apiv3.CodeNotSameAccount)
		}

		// Enroll "guard-box" as kind="machine" and open a session on it.
		oldTok, _ := enrollMachine("guard-box", "adminuser", "machine", false)
		sessID := openSession(t, oldTok, "guard-agent")

		// Kind mismatch ("application" against existing "machine") -> 409 machine_mismatch.
		kmResp, kmBody := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": "guard-box",
			"account": "adminuser",
			"kind":    "application",
		}, nil, nil)
		if kmResp.StatusCode != http.StatusCreated {
			t.Fatalf("enroll kind mismatch status=%d", kmResp.StatusCode)
		}
		kmCode := kmBody["user_code"].(string)
		kmAppResp, kmAppBody := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+kmCode+"/approve", map[string]any{"replace": true}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if kmAppResp.StatusCode != http.StatusConflict || kmAppBody["error"] != string(apiv3.CodeMachineMismatch) {
			t.Fatalf("kind mismatch approve status=%d body=%v, want 409 %s", kmAppResp.StatusCode, kmAppBody, apiv3.CodeMachineMismatch)
		}

		// Active machine without replace=true -> 409 machine_active.
		repResp, repBody := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
			"machine": "guard-box",
			"account": "adminuser",
			"kind":    "machine",
		}, nil, nil)
		if repResp.StatusCode != http.StatusCreated {
			t.Fatalf("enroll replacement status=%d", repResp.StatusCode)
		}
		repCode := repBody["user_code"].(string)
		repDevice := repBody["device_code"].(string)
		noRepResp, noRepBody := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+repCode+"/approve", map[string]any{"replace": false}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if noRepResp.StatusCode != http.StatusConflict || noRepBody["error"] != string(apiv3.CodeMachineActive) {
			t.Fatalf("approve without replace status=%d body=%v, want 409 %s", noRepResp.StatusCode, noRepBody, apiv3.CodeMachineActive)
		}

		// Approve with replace=true -> 200, exchange revokes old token and ends open session.
		yesRepResp, yesRepBody := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+repCode+"/approve", map[string]any{"replace": true}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if yesRepResp.StatusCode != http.StatusOK {
			t.Fatalf("approve with replace status=%d body=%v", yesRepResp.StatusCode, yesRepBody)
		}
		exResp, exBody := doJSON(http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": repDevice}, nil, nil)
		if exResp.StatusCode != http.StatusOK || exBody["replaced"] != true {
			t.Fatalf("exchange replacement status=%d body=%v", exResp.StatusCode, exBody)
		}

		var endedAt *time.Time
		var endReason *string
		if err := pool.QueryRow(ctx, `SELECT ended_at, end_reason FROM sessions WHERE id = $1`, sessID).Scan(&endedAt, &endReason); err != nil {
			t.Fatalf("query replaced session: %v", err)
		}
		if endedAt == nil || endReason == nil || *endReason != "token_revoked" {
			t.Fatalf("expected replaced machine session ended with token_revoked, got ended_at=%v end_reason=%v", endedAt, endReason)
		}
	})

	// --- 2. Machine Lifecycle Security (revoke, withdraw, merge, self-revoke) ---
	t.Run("machine revoke withdraw merge and self-revoke end sessions and enforce guards", func(t *testing.T) {
		assertSessionEnded := func(label string, sessionID int64) {
			t.Helper()
			var endedAt *time.Time
			var endReason *string
			if err := pool.QueryRow(ctx, `SELECT ended_at, end_reason FROM sessions WHERE id = $1`, sessionID).Scan(&endedAt, &endReason); err != nil {
				t.Fatalf("%s: query session %d: %v", label, sessionID, err)
			}
			if endedAt == nil || endReason == nil || *endReason != "token_revoked" {
				t.Fatalf("%s: session %d expected ended_at!=nil end_reason=token_revoked, got ended_at=%v end_reason=%v", label, sessionID, endedAt, endReason)
			}
		}

		// 2a. Admin revoke ends open sessions.
		revTok, revMachID := enrollMachine("box-revoke", "adminuser", "machine", false)
		revSessID := openSession(t, revTok, "agent-rev")
		resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/machines/%d/revoke", revMachID), map[string]any{"reason": "security test"}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin revoke status=%d body=%v", resp.StatusCode, body)
		}
		if body["sessions_ended"] != float64(1) {
			t.Fatalf("admin revoke sessions_ended=%v, want 1", body["sessions_ended"])
		}
		assertSessionEnded("admin revoke", revSessID)

		// 2b. Admin withdraw ends open sessions.
		wdTok, wdMachID := enrollMachine("box-withdraw", "adminuser", "machine", false)
		wdSessID := openSession(t, wdTok, "agent-wd")
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/machines/%d/withdraw", wdMachID), map[string]any{"reason": "decommissioned"}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin withdraw status=%d body=%v", resp.StatusCode, body)
		}
		if body["sessions_ended"] != float64(1) {
			t.Fatalf("admin withdraw sessions_ended=%v, want 1", body["sessions_ended"])
		}
		assertSessionEnded("admin withdraw", wdSessID)

		// 2c. Admin merge revokes source token and ends open sessions.
		srcTok, srcMachID := enrollMachine("box-merge-src", "adminuser", "machine", false)
		_, dstMachID := enrollMachine("box-merge-dst", "adminuser", "machine", false)
		srcSessID := openSession(t, srcTok, "agent-merge")
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/machines/%d/merge", srcMachID), map[string]any{"into_id": dstMachID, "reason": "duplicate"}, map[string]string{"X-Agora-Interface": "1"}, adminCookies)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin merge status=%d body=%v", resp.StatusCode, body)
		}
		if body["sessions_ended"] != float64(1) {
			t.Fatalf("admin merge sessions_ended=%v, want 1", body["sessions_ended"])
		}
		assertSessionEnded("admin merge", srcSessID)
		// Source token must no longer authenticate.
		afterMergeResp, _ := doJSON(http.MethodGet, "/api/v3/machines", nil, map[string]string{"X-Agora-Token": srcTok}, nil)
		if afterMergeResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected merged source token to return 401, got %d", afterMergeResp.StatusCode)
		}

		// 2d. Self-revoke forbids application tokens and operator tokens, allows machine tokens and ends sessions.
		appTok, _ := enrollMachine("app-client", "adminuser", "application", false)
		appRevResp, _ := doJSON(http.MethodPost, "/api/v3/connector/revoke", map[string]any{"reason": "self"}, map[string]string{"X-Agora-Token": appTok}, nil)
		if appRevResp.StatusCode != http.StatusForbidden {
			t.Fatalf("application token self-revoke status=%d, want 403", appRevResp.StatusCode)
		}

		opMach, err := machRepo.CreateMachine(ctx, domain.Machine{
			OwnerUserID: adminUserID,
			Name:        "op-host",
			Kind:        "machine",
			IsOperator:  true,
		})
		if err != nil {
			t.Fatalf("create operator machine: %v", err)
		}
		rawOpTok := "agora2-operatortoken00000000000000000000000000000000"
		if _, err := machRepo.CreateMachineToken(ctx, domain.MachineToken{
			MachineID: opMach.ID,
			TokenHash: app.SHA256Hex(rawOpTok),
			IssuedAt:  clk.Now().UTC(),
			IssuedVia: "bootstrap",
		}); err != nil {
			t.Fatalf("create operator token: %v", err)
		}
		opRevResp, _ := doJSON(http.MethodPost, "/api/v3/connector/revoke", map[string]any{"reason": "self"}, map[string]string{"X-Agora-Token": rawOpTok}, nil)
		if opRevResp.StatusCode != http.StatusForbidden {
			t.Fatalf("operator token self-revoke status=%d, want 403", opRevResp.StatusCode)
		}

		selfTok, _ := enrollMachine("box-self-revoke", "adminuser", "machine", false)
		selfSessID := openSession(t, selfTok, "agent-self")
		selfResp, selfBody := doJSON(http.MethodPost, "/api/v3/connector/revoke", map[string]any{"reason": "uninstall"}, map[string]string{"X-Agora-Token": selfTok}, nil)
		if selfResp.StatusCode != http.StatusOK {
			t.Fatalf("machine self-revoke status=%d body=%v", selfResp.StatusCode, selfBody)
		}
		if selfBody["sessions_ended"] != float64(1) {
			t.Fatalf("machine self-revoke sessions_ended=%v, want 1", selfBody["sessions_ended"])
		}
		assertSessionEnded("machine self-revoke", selfSessID)
	})

	// --- 3. Token Rotation Overlap Verification ---
	t.Run("rotation overlap verifies active successor token", func(t *testing.T) {
		rotTok, rotMachID := enrollMachine("box-rot", "adminuser", "machine", false)

		// Simulate rotation:<successor_id> overlap window.
		now := clk.Now().UTC()
		var oldTokID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM machine_tokens WHERE machine_id = $1 AND revoked_at IS NULL`, rotMachID).Scan(&oldTokID); err != nil {
			t.Fatalf("find initial token: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			UPDATE machine_tokens
			SET revoked_at = $1, revoked_by = 'rotation', revoked_reason = 'rotation:0'
			WHERE id = $2
		`, now, oldTokID); err != nil {
			t.Fatalf("mark old token rotated: %v", err)
		}
		succTok := "agora2-successortoken0000000000000000000000000000000"
		createdSucc, err := machRepo.CreateMachineToken(ctx, domain.MachineToken{
			MachineID: rotMachID,
			TokenHash: app.SHA256Hex(succTok),
			IssuedAt:  now,
			IssuedVia: "enrollment",
		})
		if err != nil {
			t.Fatalf("create successor token: %v", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE machine_tokens SET revoked_reason = $1 WHERE id = $2`, fmt.Sprintf("rotation:%d", createdSucc.ID), oldTokID); err != nil {
			t.Fatalf("link successor id: %v", err)
		}

		// Within 5-minute overlap with active successor -> 200.
		clk.now = now.Add(2 * time.Minute)
		okResp, _ := doJSON(http.MethodGet, "/api/v3/machines", nil, map[string]string{"X-Agora-Token": rotTok}, nil)
		if okResp.StatusCode != http.StatusOK {
			t.Fatalf("expected rotated token with active successor to authenticate (200), got %d", okResp.StatusCode)
		}

		// Revoke successor while STILL within 5-minute overlap -> old token MUST be rejected (401)!
		if _, err := pool.Exec(ctx, `
			UPDATE machine_tokens
			SET revoked_at = $1, revoked_by = 'adminuser', revoked_reason = 'compromised'
			WHERE id = $2
		`, clk.Now().UTC(), createdSucc.ID); err != nil {
			t.Fatalf("revoke successor token: %v", err)
		}
		rejResp, rejBody := doJSON(http.MethodGet, "/api/v3/machines", nil, map[string]string{"X-Agora-Token": rotTok}, nil)
		if rejResp.StatusCode != http.StatusUnauthorized || rejBody["error"] != string(apiv3.CodeTokenRevoked) {
			t.Fatalf("expected rotated token with revoked successor to return 401 token_revoked, got status=%d body=%v", rejResp.StatusCode, rejBody)
		}

		// Even if a brand-new token is later issued on the machine (different ID), the old rotation:<old_succ> must remain dead.
		if _, err := machRepo.CreateMachineToken(ctx, domain.MachineToken{
			MachineID: rotMachID,
			TokenHash: app.SHA256Hex("agora2-thirdtoken00000000000000000000000000000000000"),
			IssuedAt:  clk.Now().UTC(),
			IssuedVia: "enrollment",
		}); err != nil {
			t.Fatalf("create third token: %v", err)
		}
		stillDeadResp, _ := doJSON(http.MethodGet, "/api/v3/machines", nil, map[string]string{"X-Agora-Token": rotTok}, nil)
		if stillDeadResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected old rotation:<revoked_id> token to stay rejected after re-enrollment, got %d", stillDeadResp.StatusCode)
		}
	})

	// --- 5. Login Audit (new_ip) & Email Login ---
	t.Run("email login and real new_ip login audit", func(t *testing.T) {
		// Login by email address (mixed case) succeeds.
		emailResp, emailBody := doJSON(http.MethodPost, "/api/v3/ui/login", map[string]any{
			"login": "ADMIN@EXAMPLE.COM",
			"code":  "super-secret-code-1234",
		}, map[string]string{"X-Agora-Interface": "1"}, nil)
		if emailResp.StatusCode != http.StatusOK {
			t.Fatalf("email login status=%d body=%v", emailResp.StatusCode, emailBody)
		}
		if emailBody["user"].(map[string]any)["login"] != "adminuser" {
			t.Fatalf("email login returned user=%v, want adminuser", emailBody["user"])
		}

		// Verify new_ip computation via AuthService.Login with distinct remote IPs.
		if _, err := authSvc.Login(ctx, app.LoginInput{
			Login:     "admin@example.com",
			Code:      "super-secret-code-1234",
			RemoteIP:  "10.10.0.1",
			UserAgent: "test-browser",
		}); err != nil {
			t.Fatalf("first login from 10.10.0.1 failed: %v", err)
		}
		var firstNewIP bool
		if err := pool.QueryRow(ctx, `SELECT new_ip FROM ui_logins WHERE user_id = $1 AND ip = '10.10.0.1' ORDER BY id DESC LIMIT 1`, adminUserID).Scan(&firstNewIP); err != nil {
			t.Fatalf("query first login new_ip: %v", err)
		}
		if !firstNewIP {
			t.Fatalf("expected first successful login from 10.10.0.1 to have new_ip=true")
		}

		// Second login from same IP -> new_ip=false.
		if _, err := authSvc.Login(ctx, app.LoginInput{
			Login:     "adminuser",
			Code:      "super-secret-code-1234",
			RemoteIP:  "10.10.0.1",
			UserAgent: "test-browser",
		}); err != nil {
			t.Fatalf("second login from 10.10.0.1 failed: %v", err)
		}
		var secondNewIP bool
		if err := pool.QueryRow(ctx, `SELECT new_ip FROM ui_logins WHERE user_id = $1 AND ip = '10.10.0.1' ORDER BY id DESC LIMIT 1`, adminUserID).Scan(&secondNewIP); err != nil {
			t.Fatalf("query second login new_ip: %v", err)
		}
		if secondNewIP {
			t.Fatalf("expected repeat login from 10.10.0.1 to have new_ip=false")
		}

		// Failed login from a never-seen IP -> ok=false, new_ip=false.
		if _, err := authSvc.Login(ctx, app.LoginInput{
			Login:     "adminuser",
			Code:      "wrong-code-1234",
			RemoteIP:  "10.10.0.2",
			UserAgent: "test-browser",
		}); err == nil {
			t.Fatalf("expected wrong code login to fail")
		}
		var failNewIP bool
		if err := pool.QueryRow(ctx, `SELECT new_ip FROM ui_logins WHERE user_id = $1 AND ip = '10.10.0.2' ORDER BY id DESC LIMIT 1`, adminUserID).Scan(&failNewIP); err != nil {
			t.Fatalf("query failed login new_ip: %v", err)
		}
		if failNewIP {
			t.Fatalf("expected failed login from 10.10.0.2 to have new_ip=false")
		}

		// Successful login from that new IP -> new_ip=true.
		if _, err := authSvc.Login(ctx, app.LoginInput{
			Login:     "admin@example.com",
			Code:      "super-secret-code-1234",
			RemoteIP:  "10.10.0.2",
			UserAgent: "test-browser",
		}); err != nil {
			t.Fatalf("successful login from 10.10.0.2 failed: %v", err)
		}
		var newIPAfterFail bool
		if err := pool.QueryRow(ctx, `SELECT new_ip FROM ui_logins WHERE user_id = $1 AND ip = '10.10.0.2' AND ok = TRUE ORDER BY id DESC LIMIT 1`, adminUserID).Scan(&newIPAfterFail); err != nil {
			t.Fatalf("query successful login from 10.10.0.2: %v", err)
		}
		if !newIPAfterFail {
			t.Fatalf("expected first successful login from 10.10.0.2 to have new_ip=true")
		}
	})
}
