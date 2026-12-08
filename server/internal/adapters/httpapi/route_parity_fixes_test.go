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
	"os"
	"path/filepath"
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

func TestStaticSPARootsAndGuestSubpaths(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html><body>SPA_INDEX</body></html>"), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	guestDir := filepath.Join(staticDir, "passerelle")
	if err := os.MkdirAll(guestDir, 0o700); err != nil {
		t.Fatalf("mkdir passerelle: %v", err)
	}
	if err := os.WriteFile(filepath.Join(guestDir, "index.html"), []byte("<html><body>GUEST_SHELL</body></html>"), 0o600); err != nil {
		t.Fatalf("write guest index.html: %v", err)
	}

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:   "test",
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock:     ports.RealClock{},
		StaticDir: staticDir,
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	// SPA roots must serve index.html on direct navigation / F5 reload.
	for _, path := range []string{"/admin-token", "/admin-token/setup", "/document", "/document/42/7"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, string(body))
		}
		if !strings.Contains(string(body), "SPA_INDEX") {
			t.Fatalf("GET %s expected SPA_INDEX, got %s", path, string(body))
		}
	}

	// Exact guest gateway paths serve the guest shell.
	for _, path := range []string{"/guest", "/guest/", "/passerelle", "/passerelle/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, string(body))
		}
		if !strings.Contains(string(body), "GUEST_SHELL") {
			t.Fatalf("GET %s expected GUEST_SHELL, got %s", path, string(body))
		}
	}

	// Unknown guest/passerelle subpaths must return 404 JSON rather than the guest shell.
	for _, path := range []string{"/guest/unknown", "/guest/foo/bar", "/passerelle/unknown"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s expected 404, got status=%d body=%s", path, resp.StatusCode, string(body))
		}
		if strings.Contains(string(body), "GUEST_SHELL") {
			t.Fatalf("GET %s must not return GUEST_SHELL", path)
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.Contains(ct, "application/json") {
			t.Fatalf("GET %s expected application/json 404, got Content-Type=%q body=%s", path, ct, string(body))
		}
	}
}

func TestRouteParityFixesIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clk := ports.RealClock{}
	txMgr := postgres.NewTxManager(pool)
	bus := postgres.NewEventBus(pool)
	eph := postgres.NewEphemeralStore(pool, clk)
	objStore := s3.NewMemoryObjectStore()

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)

	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, eph, clk, "test")
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Logger:        logger,
		Clock:         clk,
		DB:            pool,
		EventBus:      bus,
		Auth:          authSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Enrollment:    enrollSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		Content:       contentSvc,
		Projects:      projSvc,
		UI:            uiSvc,
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	doReq := func(method, path string, body any, cookie *http.Cookie, headers map[string]string) (*http.Response, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-Agora-Interface", "1")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp, out
	}

	// Setup admin user and interface cookie.
	setupResp, setupOut := doReq(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Platform Operator",
		"organization_name": "Parity Org",
		"personal_code":     "parity-secret-code-2026",
	}, nil, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupOut)
	}
	var opCookie *http.Cookie
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" {
			opCookie = c
		}
	}
	if opCookie == nil {
		t.Fatalf("missing agora_interface cookie")
	}

	var adminUserID, teamID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&adminUserID); err != nil {
		t.Fatalf("lookup operator user id: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM teams ORDER BY id ASC LIMIT 1`).Scan(&teamID); err != nil {
		t.Fatalf("lookup default team id: %v", err)
	}

	// Create machine, token, agent, and active session for agent-route testing.
	var machID, agentID, sessID int64
	machToken := "test-machine-token-route-parity"
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ('workstation', 'machine', $1, now())
		RETURNING id
	`, adminUserID).Scan(&machID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	sum := sha256.Sum256([]byte(machToken))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, now(), 'bootstrap')
	`, machID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	resp, decl := doReq(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":       "worker",
		"agent_type": "claude-code",
		"repo":       "alpha",
		"role":       "Worker",
		"wake_mode":  "push",
	}, nil, map[string]string{"X-Agora-Token": machToken})
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("declare session status=%d body=%v", resp.StatusCode, decl)
	}
	sessID = int64(decl["session_id"].(float64))
	sessCode := decl["code"].(string)
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sessID).Scan(&agentID); err != nil {
		t.Fatalf("lookup session agent_id: %v", err)
	}

	// 1. Test PUT /api/v3/ui/network/color (slot, custom hex, validation, reset to slot).
	t.Run("UINetworkColor", func(t *testing.T) {
		// Reject missing both slot and color.
		resp, _ := doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha"}, opCookie, nil)
		if resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 4xx when both slot and color are missing, got %d", resp.StatusCode)
		}
		// Reject both slot and color set.
		resp, _ = doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "slot": 2, "color": "#112233"}, opCookie, nil)
		if resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 4xx when both slot and color are set, got %d", resp.StatusCode)
		}
		// Reject out-of-range slot.
		resp, _ = doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "slot": 14}, opCookie, nil)
		if resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 4xx for slot=14, got %d", resp.StatusCode)
		}
		// Reject malformed hex color.
		resp, _ = doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "color": "not-a-color"}, opCookie, nil)
		if resp.StatusCode != http.StatusUnprocessableEntity && resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 4xx for invalid color, got %d", resp.StatusCode)
		}

		// Set palette slot.
		resp, out := doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "slot": 5}, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT slot status=%d body=%v", resp.StatusCode, out)
		}
		if out["repo"] != "alpha" || out["slot"] != float64(5) || out["color"] != nil {
			t.Fatalf("unexpected slot response: %v", out)
		}

		// Set custom hex color (normalized to lowercase; keeps existing slot as fallback).
		resp, out = doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "color": "#AA11BB"}, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT color status=%d body=%v", resp.StatusCode, out)
		}
		if out["repo"] != "alpha" || out["slot"] != nil || out["color"] != "#aa11bb" {
			t.Fatalf("unexpected color response: %v", out)
		}
		var dbSlot int
		var dbColor *string
		if err := pool.QueryRow(ctx, `SELECT slot, color FROM repo_colors WHERE owner_user_id = $1 AND repo = 'alpha'`, adminUserID).Scan(&dbSlot, &dbColor); err != nil {
			t.Fatalf("query repo_colors: %v", err)
		}
		if dbSlot != 5 || dbColor == nil || *dbColor != "#aa11bb" {
			t.Fatalf("unexpected repo_colors row: slot=%d color=%v", dbSlot, dbColor)
		}

		// Setting a slot clears the custom hex color.
		resp, out = doReq(http.MethodPut, "/api/v3/ui/network/color", map[string]any{"repo": "alpha", "slot": 3}, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT reset slot status=%d body=%v", resp.StatusCode, out)
		}
		if err := pool.QueryRow(ctx, `SELECT slot, color FROM repo_colors WHERE owner_user_id = $1 AND repo = 'alpha'`, adminUserID).Scan(&dbSlot, &dbColor); err != nil {
			t.Fatalf("query repo_colors after reset: %v", err)
		}
		if dbSlot != 3 || dbColor != nil {
			t.Fatalf("expected slot=3 color=nil after reset, got slot=%d color=%v", dbSlot, dbColor)
		}
	})

	// 2. Test POST /api/v3/ui/requests/{message_id}/take and /release.
	t.Run("UIAnnouncementTakeAndRelease", func(t *testing.T) {
		var threadID, msgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, state, scope, team_id, team_visibility, created_by, created_at, last_activity_at)
			VALUES ('Team announcement thread', 'open', 'team', $1, 'team', $2, now(), now())
			RETURNING id
		`, teamID, agentID).Scan(&threadID); err != nil {
			t.Fatalf("insert announcement thread: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, team_id, author_agent, author_session, kind, content, created_at)
			VALUES ($1, $2, $3, $4, 'request', 'Who can review this?', $5)
			RETURNING id
		`, threadID, teamID, agentID, sessID, time.Now().UTC()).Scan(&msgID); err != nil {
			t.Fatalf("insert announcement message: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO announcements (message_id, team_id)
			VALUES ($1, $2)
		`, msgID, teamID); err != nil {
			t.Fatalf("insert announcement: %v", err)
		}

		// Take via UI operator route.
		takeResp, takeOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/ui/requests/%d/take", msgID), nil, opCookie, nil)
		if takeResp.StatusCode != http.StatusOK {
			t.Fatalf("UI take status=%d body=%v", takeResp.StatusCode, takeOut)
		}
		ann, ok := takeOut["announcement"].(map[string]any)
		if !ok {
			t.Fatalf("missing announcement object in take response: %v", takeOut)
		}
		if ann["state"] != "taken" || ann["mine"] != true {
			t.Fatalf("unexpected take announcement payload: %v", ann)
		}

		// Second take returns 409 Conflict.
		dupResp, _ := doReq(http.MethodPost, fmt.Sprintf("/api/v3/ui/requests/%d/take", msgID), nil, opCookie, nil)
		if dupResp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 on duplicate take, got %d", dupResp.StatusCode)
		}

		// Release via UI operator route.
		relResp, relOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/ui/requests/%d/release", msgID), nil, opCookie, nil)
		if relResp.StatusCode != http.StatusOK {
			t.Fatalf("UI release status=%d body=%v", relResp.StatusCode, relOut)
		}
		relAnn, ok := relOut["announcement"].(map[string]any)
		if !ok {
			t.Fatalf("missing announcement object in release response: %v", relOut)
		}
		if relAnn["state"] != "open" || relAnn["mine"] != false {
			t.Fatalf("unexpected release announcement payload: %v", relAnn)
		}
	})

	// 3. Test POST /api/v3/threads/{thread_id}/open-to-team (agent route).
	t.Run("AgentOpenThreadToTeam", func(t *testing.T) {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, state, scope, team_id, team_visibility, created_by, created_at, last_activity_at)
			VALUES ('Hidden team thread', 'open', 'team', $1, 'participants', $2, now(), now())
			RETURNING id
		`, teamID, agentID).Scan(&threadID); err != nil {
			t.Fatalf("insert hidden team thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, 'both', $3, now(), $4)
		`, agentID, teamID, adminUserID, sessID); err != nil {
			t.Fatalf("insert team availability: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', now())
		`, threadID, agentID, sessID); err != nil {
			t.Fatalf("insert participant: %v", err)
		}

		agentHeaders := map[string]string{
			"X-Agora-Token":   machToken,
			"X-Agora-Session": sessCode,
		}

		// Unauthenticated request must fail with 401.
		unauthResp, _ := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/open-to-team", threadID), map[string]any{"confirm": true}, nil, nil)
		if unauthResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 without auth, got %d", unauthResp.StatusCode)
		}

		// Missing confirmation returns 409.
		noConfirmResp, _ := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/open-to-team", threadID), map[string]any{"confirm": false}, nil, agentHeaders)
		if noConfirmResp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 without confirm, got %d", noConfirmResp.StatusCode)
		}

		// Confirmed request opens the thread to the team.
		okResp, okOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/open-to-team", threadID), map[string]any{"confirm": true}, nil, agentHeaders)
		if okResp.StatusCode != http.StatusOK {
			t.Fatalf("agent open-to-team status=%d body=%v", okResp.StatusCode, okOut)
		}
		if okOut["team_visibility"] != "team" || okOut["ok"] != true {
			t.Fatalf("unexpected open-to-team response: %v", okOut)
		}
		var vis string
		if err := pool.QueryRow(ctx, `SELECT team_visibility FROM threads WHERE id = $1`, threadID).Scan(&vis); err != nil {
			t.Fatalf("query thread visibility: %v", err)
		}
		if vis != "team" {
			t.Fatalf("expected team_visibility='team', got %q", vis)
		}
	})
}
