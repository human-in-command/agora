package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

// End-to-end sealing of the cloisonned /admin console overview against a real
// PostgreSQL: a non-admin member receives 403 not_platform_admin, and the
// platform administrator reads the platform shape without a single byte of
// another account's private threads or messages.

func TestAdminConsoleOverviewSealingPG17(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	clk := ports.RealClock{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := newSealingTestEventBus()

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test-admin-console")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	uiSvc := app.NewUIService(postgres.NewUIRepo(pool), clk, "test")

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-admin-console",
		Commit:     "testcommit",
		Clock:      clk,
		Logger:     logger,
		DB:         pool,
		EventBus:   bus,
		Ephemeral:  ephemeral,
		Auth:       authSvc,
		Enrollment: enrollSvc,
		Machines:   machineSvc,
		Sessions:   sessionSvc,
		Messaging:  messagingSvc,
		UI:         uiSvc,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	client := srv.Client()

	postJSON := func(path string, body any, cookie *http.Cookie) (*http.Response, string) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s: %v", path, err)
		}
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(string(raw)))
		if err != nil {
			t.Fatalf("new request %s: %v", path, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agora-Interface", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		defer resp.Body.Close()
		rawBody, _ := io.ReadAll(resp.Body)
		return resp, string(rawBody)
	}

	// 1. Bootstrap the platform administrator (first account).
	resp, raw := postJSON("/api/v3/ui/setup", map[string]any{
		"login":             "rootadmin",
		"display_name":      "Root Admin",
		"email":             "rootadmin@example.test",
		"organization_name": "Sealing Org",
		"personal_code":     "AdminSealingCode1234!",
	}, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("setup status=%d body=%s", resp.StatusCode, raw)
	}
	var adminCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			adminCookie = c
			break
		}
	}
	if adminCookie == nil {
		t.Fatalf("expected admin session cookie")
	}

	var orgID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM organizations ORDER BY id ASC LIMIT 1`).Scan(&orgID); err != nil {
		t.Fatalf("query org: %v", err)
	}

	// 2. Invite a second, non-admin member and accept the invitation.
	invResp, invRaw := postJSON(fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member"}, adminCookie)
	if invResp.StatusCode != http.StatusCreated && invResp.StatusCode != http.StatusOK {
		t.Fatalf("create invitation status=%d body=%s", invResp.StatusCode, invRaw)
	}
	var invBody struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(invRaw), &invBody)
	if strings.TrimSpace(invBody.Code) == "" {
		t.Fatalf("expected invitation code: %s", invRaw)
	}
	accResp, accRaw := postJSON("/api/v3/ui/invitations/accept", map[string]any{
		"code":          invBody.Code,
		"login":         "plainmember",
		"display_name":  "Plain Member",
		"personal_code": "MemberSealingCode1234!",
	}, nil)
	if accResp.StatusCode != http.StatusOK && accResp.StatusCode != http.StatusCreated {
		t.Fatalf("accept invitation status=%d body=%s", accResp.StatusCode, accRaw)
	}
	var memberCookie *http.Cookie
	for _, c := range accResp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			memberCookie = c
			break
		}
	}
	if memberCookie == nil {
		t.Fatalf("expected member session cookie")
	}

	// 3. Seed the member's private life: a personal thread and a message whose
	// contents must never appear in any admin overview response.
	var memberID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'plainmember'`).Scan(&memberID); err != nil {
		t.Fatalf("query member: %v", err)
	}
	var memberAgentID int64
	if err := pool.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain')
	`, memberID).Scan(&memberAgentID); err != nil {
		t.Fatalf("query member human agent: %v", err)
	}
	const privateSubject = "Member private sealing thread subject"
	const privateContent = "Member private sealing message content zebra-quartz"
	var privateThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, state, scope, owner_user_id, created_at, last_activity_at)
		VALUES ($1, $2, 'open', 'personal', $3, $4, $4)
		RETURNING id
	`, privateSubject, memberAgentID, memberID, clk.Now().UTC()).Scan(&privateThreadID); err != nil {
		t.Fatalf("insert private thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, $5)
	`, privateThreadID, memberID, memberAgentID, privateContent, clk.Now().UTC()); err != nil {
		t.Fatalf("insert private message: %v", err)
	}

	getOverview := func(cookie *http.Cookie) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v3/admin/overview", nil)
		if err != nil {
			t.Fatalf("new overview request: %v", err)
		}
		req.Header.Set("X-Agora-Interface", "1")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("get overview: %v", err)
		}
		defer resp.Body.Close()
		rawBody, _ := io.ReadAll(resp.Body)
		return resp, string(rawBody)
	}

	// 4. The non-admin member is sealed out with 403 not_platform_admin.
	memberResp, memberRaw := getOverview(memberCookie)
	if memberResp.StatusCode != http.StatusForbidden {
		t.Fatalf("member overview status = %d, want 403 (body: %s)", memberResp.StatusCode, memberRaw)
	}
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(memberRaw), &refusal); err != nil || refusal.Error != "not_platform_admin" {
		t.Fatalf("member refusal error = %q, want not_platform_admin (body: %s)", refusal.Error, memberRaw)
	}

	// 5. The platform administrator reads the full overview shape, and not a
	// single byte of the member's private thread or message appears in it.
	adminResp, adminRaw := getOverview(adminCookie)
	if adminResp.StatusCode != http.StatusOK {
		t.Fatalf("admin overview status = %d, want 200 (body: %s)", adminResp.StatusCode, adminRaw)
	}
	for _, leaked := range []string{privateSubject, privateContent, "plainmember@example", "MemberSealingCode"} {
		if strings.Contains(adminRaw, leaked) {
			t.Fatalf("admin overview leaks private content %q (body: %s)", leaked, adminRaw)
		}
	}
	var overview struct {
		System struct {
			Version            string `json:"version"`
			Commit             string `json:"commit"`
			DbOK               bool   `json:"db_ok"`
			ActiveSessions     int64  `json:"active_sessions"`
			ActiveMachines     int64  `json:"active_machines"`
			PendingEnrollments int64  `json:"pending_enrollments"`
		} `json:"system"`
		Users []struct {
			ID            int64  `json:"id"`
			Login         string `json:"login"`
			DisplayName   string `json:"display_name"`
			PlatformAdmin bool   `json:"platform_admin"`
			State         string `json:"state"`
			MachineCount  int64  `json:"machine_count"`
			SessionCount  int64  `json:"session_count"`
			CreatedAt     string `json:"created_at"`
		} `json:"users"`
		Organizations []struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			MemberCount int64  `json:"member_count"`
			TeamCount   int64  `json:"team_count"`
		} `json:"organizations"`
		Machines []struct {
			Name       string  `json:"name"`
			OwnerLogin string  `json:"owner_login"`
			Online     bool    `json:"online"`
			Retired    bool    `json:"retired"`
			LastSeenAt *string `json:"last_seen_at"`
		} `json:"machines"`
	}
	if err := json.Unmarshal([]byte(adminRaw), &overview); err != nil {
		t.Fatalf("unmarshal overview: %v (body: %s)", err, adminRaw)
	}
	if overview.System.Version != "test-admin-console" || overview.System.Commit != "testcommit" {
		t.Fatalf("system version/commit mismatch: %+v", overview.System)
	}
	if !overview.System.DbOK {
		t.Fatalf("expected db_ok = true: %+v", overview.System)
	}
	if len(overview.Users) != 2 {
		t.Fatalf("expected 2 users in overview, got %d (body: %s)", len(overview.Users), adminRaw)
	}
	logins := map[string]bool{}
	for _, u := range overview.Users {
		logins[u.Login] = true
		if u.Login == "plainmember" {
			if u.PlatformAdmin {
				t.Fatalf("plainmember must not be platform_admin: %+v", u)
			}
			// The member's only "machine" is the human interface application;
			// no agent session ever ran.
			if u.MachineCount > 1 || u.SessionCount != 0 {
				t.Fatalf("plainmember owns no real machine and no session: %+v", u)
			}
		}
		if u.CreatedAt == "" || u.State != "active" {
			t.Fatalf("unexpected user row: %+v", u)
		}
	}
	if !logins["rootadmin"] || !logins["plainmember"] {
		t.Fatalf("overview users missing rootadmin/plainmember: %v", logins)
	}
	if len(overview.Organizations) == 0 || overview.Organizations[0].MemberCount != 2 {
		t.Fatalf("unexpected organizations: %+v", overview.Organizations)
	}
}
