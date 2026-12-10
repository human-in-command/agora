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
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

// GH #3: GET /api/v3/machines says, per machine, whether the caller owns it (`mine`), and
// names the owner of the others (`owner`), which only the platform administrator sees. The
// Machines screen limits its "To decide" banner to `mine`: inventory choices are accepted
// from the owner only.
func TestMachinesMineAndOwnerPG17(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := newSealingTestEventBus()

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	srv := httptest.NewServer(httpapi.NewRouter(httpapi.Dependencies{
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
		Orchestration: orchSvc,
		UI:            uiSvc,
	}))
	defer srv.Close()
	ctx := context.Background()

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, r)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet && strings.HasPrefix(path, "/api/v3/ui/") {
			req.Header.Set("X-Agora-Interface", "1")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp, out, string(raw)
	}
	cookieHeaders := func(resp *http.Response) map[string]string {
		t.Helper()
		for _, c := range resp.Cookies() {
			if c.Name == "agora_interface" {
				return map[string]string{"Cookie": c.String(), "X-Agora-Interface": "1"}
			}
		}
		t.Fatalf("expected a session cookie")
		return nil
	}

	// The first user is the platform administrator.
	resp, _, raw := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":         "admin1",
		"display_name":  "Platform Admin",
		"email":         "admin1@example.test",
		"personal_code": "AdminMinePass1234!",
	}, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("setup status=%d body=%s", resp.StatusCode, raw)
	}
	adminHeaders := cookieHeaders(resp)

	var adminID, orgID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'admin1'`).Scan(&adminID); err != nil {
		t.Fatalf("admin id: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM organizations ORDER BY id ASC LIMIT 1`).Scan(&orgID); err != nil {
		t.Fatalf("org id: %v", err)
	}

	// A second, ordinary user, through an invitation.
	invResp, invBody, invRaw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID),
		map[string]any{"role": "member"}, adminHeaders)
	if invResp.StatusCode != http.StatusCreated && invResp.StatusCode != http.StatusOK {
		t.Fatalf("invitation status=%d body=%s", invResp.StatusCode, invRaw)
	}
	code, _ := invBody["code"].(string)
	accResp, _, accRaw := doJSON(http.MethodPost, "/api/v3/ui/invitations/accept", map[string]any{
		"code":          code,
		"login":         "member1",
		"display_name":  "Member One",
		"personal_code": "MemberMinePass1234!",
	}, nil)
	if accResp.StatusCode != http.StatusCreated && accResp.StatusCode != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", accResp.StatusCode, accRaw)
	}
	memberHeaders := cookieHeaders(accResp)
	var memberID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'member1'`).Scan(&memberID); err != nil {
		t.Fatalf("member id: %v", err)
	}

	for _, m := range []struct {
		name  string
		owner int64
	}{{"admin-box", adminID}, {"member-box", memberID}} {
		if _, err := pool.Exec(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, $2, 'machine')`,
			m.owner, m.name); err != nil {
			t.Fatalf("insert machine %s: %v", m.name, err)
		}
	}

	machines := func(headers map[string]string) map[string]map[string]any {
		t.Helper()
		resp, body, raw := doJSON(http.MethodGet, "/api/v3/machines", nil, headers)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/machines status=%d body=%s", resp.StatusCode, raw)
		}
		out := map[string]map[string]any{}
		list, _ := body["machines"].([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			name, _ := m["machine"].(string)
			out[name] = m
		}
		return out
	}

	// The administrator sees both: theirs is `mine` without `owner`, the other names its owner.
	adminView := machines(adminHeaders)
	if len(adminView) != 2 {
		t.Fatalf("admin: expected 2 machines, got %d: %v", len(adminView), adminView)
	}
	if adminView["admin-box"]["mine"] != true {
		t.Fatalf("admin-box: expected mine=true, got %v", adminView["admin-box"]["mine"])
	}
	if _, ok := adminView["admin-box"]["owner"]; ok {
		t.Fatalf("admin-box: own machine must not carry owner: %v", adminView["admin-box"])
	}
	if adminView["member-box"]["mine"] != false || adminView["member-box"]["owner"] != "member1" {
		t.Fatalf("member-box seen by admin: expected mine=false owner=member1, got mine=%v owner=%v",
			adminView["member-box"]["mine"], adminView["member-box"]["owner"])
	}

	// The ordinary user sees only their machine, as `mine`.
	memberView := machines(memberHeaders)
	if len(memberView) != 1 || memberView["member-box"]["mine"] != true {
		t.Fatalf("member: expected only member-box with mine=true, got %v", memberView)
	}
	if _, ok := memberView["member-box"]["owner"]; ok {
		t.Fatalf("member-box: own machine must not carry owner: %v", memberView["member-box"])
	}

	// GH #230: `access_cut` once every token a machine had is revoked, and it stops being
	// alive at once, whatever its last signal. A machine that never had one is not cut.
	if memberView["member-box"]["access_cut"] != false {
		t.Fatalf("member-box without a token: expected access_cut=false, got %v", memberView["member-box"]["access_cut"])
	}
	var boxID int64
	if err := pool.QueryRow(ctx, `UPDATE machines SET capabilities = '{"connector": {"version": "0.1.0"}}'
		WHERE name = 'member-box' RETURNING id`).Scan(&boxID); err != nil {
		t.Fatalf("declare member-box: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO installations (machine_id, tool, measured_at)
		VALUES ($1, 'claude-code', $2)`, boxID, clk.Now()); err != nil {
		t.Fatalf("insert installation: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machine_tokens (machine_id, token_hash, issued_via, revoked_at, revoked_reason)
		VALUES ($1, 'gh230-old', 'enrollment', $2, 'reissued'), ($1, 'gh230-new', 'enrollment', NULL, NULL)`,
		boxID, clk.Now()); err != nil {
		t.Fatalf("insert tokens: %v", err)
	}
	check := func(when string, cut bool) {
		t.Helper()
		box := machines(memberHeaders)["member-box"]
		connector, _ := box["connector"].(map[string]any)
		if box["access_cut"] != cut || connector["alive"] != !cut {
			t.Fatalf("%s: expected access_cut=%v alive=%v, got %v and %v", when, cut, !cut, box["access_cut"], connector["alive"])
		}
	}
	check("one token left", false)
	if _, err := pool.Exec(ctx, `UPDATE machine_tokens SET revoked_at = $1, revoked_reason = 'test'
		WHERE token_hash = 'gh230-new'`, clk.Now()); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	check("no token left", true)
}
