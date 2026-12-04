package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestProjectsDirectoryEndToEndPostgresAndHTTP(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, eph, clk, "test")
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test",
		Clock:      clk,
		Auth:       authSvc,
		Enrollment: enrollSvc,
		Machines:   machineSvc,
		Sessions:   sessionSvc,
		Messaging:  msgSvc,
		Projects:   projSvc,
	})
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)

	// Bootstrap operator user A and second tenant user B.
	setupRes, err := authSvc.Setup(ctx, app.SetupInput{
		Login: "owner_a", Email: "owner_a@example.test", DisplayName: "Owner A",
		OrganizationName: "OrgA", PersonalCode: "12345678",
	})
	if err != nil {
		t.Fatalf("setup owner_a: %v", err)
	}
	userB, err := authRepo.CreateUser(ctx, domain.User{
		Login: "owner_b", DisplayName: "Owner B", Email: "owner_b@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create owner_b: %v", err)
	}

	// Create machines and machine tokens for A and B.
	machA, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: setupRes.User.ID, Name: "host-a", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machA: %v", err)
	}
	rawTokA := "tok-machine-a-secret"
	if _, err := machineRepo.CreateMachineToken(ctx, domain.MachineToken{
		MachineID: machA.ID, TokenHash: app.SHA256Hex(rawTokA), IssuedAt: now, IssuedVia: "enrollment",
	}); err != nil {
		t.Fatalf("create token A: %v", err)
	}

	machB, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: userB.ID, Name: "host-b", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machB: %v", err)
	}
	rawTokB := "tok-machine-b-secret"
	if _, err := machineRepo.CreateMachineToken(ctx, domain.MachineToken{
		MachineID: machB.ID, TokenHash: app.SHA256Hex(rawTokB), IssuedAt: now, IssuedVia: "enrollment",
	}); err != nil {
		t.Fatalf("create token B: %v", err)
	}

	// Helper to perform HTTP requests against httptest.Server.
	doJSON := func(method, path string, headers map[string]string, body any) (int, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, rdr)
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
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		return resp.StatusCode, decoded, string(raw)
	}

	authMachineA := map[string]string{"X-Agora-Token": rawTokA}
	authOperatorA := map[string]string{
		"Cookie":            "agora_interface=" + setupRes.CookieToken,
		"X-Agora-Interface": "1",
	}

	// Declare sessions on host-a: alice (repo agora), bob (repo agora), p1owner (repo billing-core), ext (repo agora).
	declareSess := func(name, repo string) (int64, string) {
		st, m, raw := doJSON(http.MethodPost, "/api/v3/sessions", authMachineA, map[string]any{
			"agent_type": "gemini",
			"adapter":    "gemini",
			"name":       name,
			"repo":       repo,
			"role":       "worker",
		})
		if st != http.StatusOK {
			t.Fatalf("declare session %s: status=%d raw=%s", name, st, raw)
		}
		return int64(m["session_id"].(float64)), m["code"].(string)
	}

	aliceID, _ := declareSess("b4-alice", "agora")
	bobID, bobCode := declareSess("b4-bob", "agora")
	p1OwnerID, _ := declareSess("b4-p1-owner", "billing-core")
	extID, _ := declareSess("b4-ext", "agora")

	authSess := func(id int64) map[string]string {
		return map[string]string{
			"X-Agora-Token":   rawTokA,
			"X-Agora-Session": fmt.Sprintf("%d", id),
		}
	}
	authMachineB := map[string]string{"X-Agora-Token": rawTokB}

	// 1. Create project 1 & verify tenant B gets 404.
	st, p1Map, raw := doJSON(http.MethodPost, "/api/v3/projects", authSess(aliceID), map[string]any{
		"display_name": "billing-core",
		"remote":       "git@forge.local:org/billing-core.git",
		"path":         "/srv/repos/billing-core",
		"machine":      "host-a",
	})
	if st != http.StatusCreated {
		t.Fatalf("POST /api/v3/projects: status=%d raw=%s", st, raw)
	}
	project1ID := int64(p1Map["id"].(float64))

	if stB, _, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/projects/%d", project1ID), authMachineB, nil); stB != http.StatusNotFound {
		t.Fatalf("tenant B GET project1: status=%d, want 404", stB)
	}

	// 2. Non-repo session alice refused (403 not_repository_session) when editing billing-core sheet.
	st, errMap, raw := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/sheet", project1ID), authSess(aliceID), map[string]any{
		"base_version": 0,
		"title":        "Billing Core Service",
		"mission":      "Handle invoice generation",
	})
	if st != http.StatusForbidden || errMap["error"] != "not_repository_session" {
		t.Fatalf("non-repo sheet edit: status=%d err=%v raw=%s", st, errMap["error"], raw)
	}

	// 3. Preflight anti-leak check catches IP / port / path.
	st, chkMap, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/sheet/check", project1ID), authSess(p1OwnerID), map[string]any{
		"title":   "Billing Core Service",
		"mission": "Runs on 10.0.0.5:8081 in /srv/repos/billing-core",
	})
	if st != http.StatusOK || chkMap["ok"] != false {
		t.Fatalf("sheet check expected ok=false: status=%d raw=%s", st, raw)
	}

	// 4. Clean sheet write by p1OwnerID succeeds.
	st, _, raw = doJSON(http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/sheet", project1ID), authSess(p1OwnerID), map[string]any{
		"base_version":     0,
		"title":            "Billing Core Service",
		"mission":          "Handle invoice generation and ledger settlement",
		"purpose":          "Authoritative billing engine",
		"what_to_ask":      []string{"invoicing", "ledger settlement"},
		"responsibilities": "Generate invoices and reconcile ledger entries.",
	})
	if st != http.StatusOK {
		t.Fatalf("PUT sheet: status=%d raw=%s", st, raw)
	}

	// 5. GET by-name (both path and query) & who-handles & versions.
	if st, _, raw = doJSON(http.MethodGet, "/api/v3/projects/by-name/billing-core", authSess(aliceID), nil); st != http.StatusOK {
		t.Fatalf("GET by-name path: status=%d raw=%s", st, raw)
	}
	if st, _, raw = doJSON(http.MethodGet, "/api/v3/projects/by-name?name=billing-core", authSess(aliceID), nil); st != http.StatusOK {
		t.Fatalf("GET by-name query: status=%d raw=%s", st, raw)
	}
	st, _, raw = doJSON(http.MethodGet, "/api/v3/projects/who-handles?topic=invoicing", authSess(aliceID), nil)
	if st != http.StatusOK || !strings.Contains(raw, "billing-core") {
		t.Fatalf("who-handles: status=%d raw=%s", st, raw)
	}
	st, verMap, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/projects/%d/versions", project1ID), authSess(aliceID), nil)
	if st != http.StatusOK || int(verMap["count"].(float64)) != 1 {
		t.Fatalf("GET versions: status=%d raw=%s", st, raw)
	}

	// 6. Dispute & Verify.
	st, dispMap, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/dispute", project1ID), authSess(bobID), map[string]any{
		"reason": "Ledger settlement scope overlaps with treasury service",
	})
	if st != http.StatusOK || dispMap["mark"] != "disputed" {
		t.Fatalf("POST dispute: status=%d raw=%s", st, raw)
	}
	st, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/verify", project1ID), authSess(p1OwnerID), nil)
	if st != http.StatusOK {
		t.Fatalf("POST verify: status=%d raw=%s", st, raw)
	}

	// 7. Create project 2, merge (same), and reversibly unmerge.
	st, p2Map, raw := doJSON(http.MethodPost, "/api/v3/projects", authSess(aliceID), map[string]any{
		"display_name": "billing-dup",
		"remote":       "git@forge.local:org/billing-dup.git",
		"path":         "/srv/repos/billing-dup",
		"machine":      "host-a",
	})
	if st != http.StatusCreated {
		t.Fatalf("POST project 2: status=%d raw=%s", st, raw)
	}
	project2ID := int64(p2Map["id"].(float64))

	st, _, raw = doJSON(http.MethodPost, "/api/v3/projects/same", authSess(aliceID), map[string]any{
		"first_repository_id":  project1ID,
		"second_repository_id": project2ID,
	})
	if st != http.StatusOK {
		t.Fatalf("POST /api/v3/projects/same: status=%d raw=%s", st, raw)
	}

	st, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/unmerge", project2ID), authSess(aliceID), nil)
	if st != http.StatusOK {
		t.Fatalf("POST unmerge: status=%d raw=%s", st, raw)
	}

	// 8. Collector-only endpoints: session refused 403 collector_only, machine succeeds.
	st, errMap, _ = doJSON(http.MethodGet, "/api/v3/projects/summary", authSess(aliceID), nil)
	if st != http.StatusForbidden || errMap["error"] != "collector_only" {
		t.Fatalf("session GET summary: status=%d err=%v, want 403 collector_only", st, errMap["error"])
	}

	st, _, raw = doJSON(http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/presences/host-a/measured", project1ID), authMachineA, map[string]any{
		"systemd_units":  []string{"billing-core.service"},
		"timers":         []string{"billing-reconcile.timer"},
		"k3s_namespaces": []string{"billing"},
		"ports":          []int{8081},
		"domains":        []string{"billing.internal.example"},
		"path":           "/srv/repos/billing-core",
	})
	if st != http.StatusOK {
		t.Fatalf("PUT measured: status=%d raw=%s", st, raw)
	}

	st, _, raw = doJSON(http.MethodPost, "/api/v3/projects/drifts", authMachineA, map[string]any{
		"machine": "host-a",
		"drifts": []map[string]any{
			{
				"repository_id": project1ID,
				"kind":          "port",
				"subject":       "tcp:8081",
				"summary":       "Listening port detected on host",
			},
		},
	})
	if st != http.StatusOK {
		t.Fatalf("POST drifts: status=%d raw=%s", st, raw)
	}

	st, sumMap, raw := doJSON(http.MethodGet, "/api/v3/projects/summary", authMachineA, nil)
	if st != http.StatusOK || int(sumMap["count"].(float64)) < 1 {
		t.Fatalf("GET summary: status=%d raw=%s", st, raw)
	}

	// 9. External thread confidentiality_notice & guest zero sheets.
	st, thMap, raw := doJSON(http.MethodPost, "/api/v3/threads", authSess(extID), map[string]any{
		"subject":      "External guest thread",
		"participants": []string{"b4-bob@host-a#" + bobCode},
	})
	if st != http.StatusCreated {
		t.Fatalf("POST thread: status=%d raw=%s", st, raw)
	}
	extThreadID := int64(thMap["id"].(float64))

	// Insert an active guest gateway directly on extThreadID.
	gwAgent, err := sessionRepo.GetOrCreateAgent(ctx, machA.ID, "guest", "guest-ext", "none", now)
	if err != nil {
		t.Fatalf("create guest agent: %v", err)
	}
	rawGWTok := "gw-token-secret-xyz"
	if _, err := pool.Exec(ctx, `
		INSERT INTO gateways (thread_id, name, agent_id, salt, code_hash, token_hash, created_by, created_by_user_id, created_at, expires_at, activated_at)
		VALUES ($1, 'Guest', $2, 'salt', 'codehash123', $3, 'owner_a@agora', $4, $5, $6, $5)`,
		extThreadID, gwAgent.ID, app.SHA256Hex(rawGWTok), setupRes.User.ID, now, now.Add(2*time.Hour),
	); err != nil {
		t.Fatalf("insert gateway: %v", err)
	}

	// extID queries /api/v3/projects -> must include non-empty confidentiality_notice.
	st, projListMap, raw := doJSON(http.MethodGet, "/api/v3/projects", authSess(extID), nil)
	if st != http.StatusOK {
		t.Fatalf("GET projects in external thread: status=%d raw=%s", st, raw)
	}
	if notice, _ := projListMap["confidentiality_notice"].(string); strings.TrimSpace(notice) == "" {
		t.Fatalf("expected non-empty confidentiality_notice, got %s", raw)
	}

	// Guest querying /api/v3/threads/{id}/sheets MUST receive 0 sheets.
	st, gsMap, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/sheets", extThreadID), map[string]string{
		"X-Agora-Passerelle": rawGWTok,
	}, nil)
	if st != http.StatusOK {
		t.Fatalf("guest GET sheets: status=%d raw=%s", st, raw)
	}
	items, _ := gsMap["items"].([]any)
	if len(items) != 0 || int(gsMap["count"].(float64)) != 0 {
		t.Fatalf("guest sheets expected 0, got %s", raw)
	}

	// 10. Services: agent creates draft, agent & machine refused 403 on publish, human publishes, collector audits exposure.
	st, svcMap, raw := doJSON(http.MethodPost, "/api/v3/services", authSess(aliceID), map[string]any{
		"repository_id":   project1ID,
		"public_name":     "billing-api",
		"audience_kind":   "link",
		"audience_target": "partner-review",
	})
	if st != http.StatusCreated {
		t.Fatalf("POST /api/v3/services: status=%d raw=%s", st, raw)
	}
	svcID := int64(svcMap["id"].(float64))

	if st, _, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID), authSess(aliceID), map[string]any{"action": "publish"}); st != http.StatusForbidden {
		t.Fatalf("agent publish service: status=%d, want 403", st)
	}
	if st, _, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID), authMachineA, map[string]any{"action": "publish"}); st != http.StatusForbidden {
		t.Fatalf("machine publish service: status=%d, want 403", st)
	}
	st, pubMap, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID), authOperatorA, map[string]any{"action": "publish"})
	if st != http.StatusOK || pubMap["state"] != "published" {
		t.Fatalf("operator publish service: status=%d raw=%s", st, raw)
	}

	st, colList, raw := doJSON(http.MethodGet, "/api/v3/services/published", authMachineA, nil)
	if st != http.StatusOK || int(colList["count"].(float64)) != 1 {
		t.Fatalf("collector GET services/published: status=%d raw=%s", st, raw)
	}
	st, expMap, raw := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/services/%d/exposure", svcID), authMachineA, map[string]any{
		"public":        true,
		"auth_required": false,
		"bind_scope":    "public",
		"endpoints":     []string{"https://billing.example.org"},
	})
	if st != http.StatusOK {
		t.Fatalf("collector PUT exposure: status=%d raw=%s", st, raw)
	}
	auditMap, _ := expMap["exposure_audit"].(map[string]any)
	if auditMap == nil || auditMap["dangerous_gap"] != true {
		t.Fatalf("expected dangerous_gap=true in exposure_audit, got %s", raw)
	}

	// 11. Repository mandates: agent & machine refused 403, operator grants & revokes.
	if st, _, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", project1ID), authSess(aliceID), map[string]any{"scope": "Autonomous deploys"}); st != http.StatusForbidden {
		t.Fatalf("agent set mandate: status=%d, want 403", st)
	}
	if st, _, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", project1ID), authMachineA, map[string]any{"scope": "Autonomous deploys"}); st != http.StatusForbidden {
		t.Fatalf("machine set mandate: status=%d, want 403", st)
	}
	st, mandMap, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", project1ID), authOperatorA, map[string]any{
		"scope":      "Routine dependency updates and tests",
		"exceptions": "Never deploy without approval",
	})
	if st != http.StatusOK || mandMap["mandate"] == nil {
		t.Fatalf("operator set mandate: status=%d raw=%s", st, raw)
	}
	st, revMap, raw := doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", project1ID), authOperatorA, nil)
	if st != http.StatusOK || revMap["mandate"] != nil {
		t.Fatalf("operator revoke mandate: status=%d raw=%s", st, raw)
	}
}
