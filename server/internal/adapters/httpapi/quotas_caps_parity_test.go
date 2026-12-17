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
)

type quotasTestClock struct {
	now time.Time
}

func (c *quotasTestClock) Now() time.Time { return c.now }

func TestQuotasCadenceDedupAndSessionCapabilitiesParity(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	clk := &quotasTestClock{now: time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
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
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		Content:       contentSvc,
		UI:            uiSvc,
		DB:            pool,
		Clock:         clk,
		Logger:        logger,
	})

	// Seed two users, two machines for user 1, one machine for user 2.
	u1, err := authRepo.CreateUser(ctx, domain.User{Login: "owner_one", Email: "owner1@example.com", DisplayName: "Owner One"})
	if err != nil {
		t.Fatalf("create u1: %v", err)
	}
	u2, err := authRepo.CreateUser(ctx, domain.User{Login: "owner_two", Email: "owner2@example.com", DisplayName: "Owner Two"})
	if err != nil {
		t.Fatalf("create u2: %v", err)
	}
	m1, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u1.ID, Name: "host-a"})
	if err != nil {
		t.Fatalf("create m1: %v", err)
	}
	m2, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u1.ID, Name: "host-b"})
	if err != nil {
		t.Fatalf("create m2: %v", err)
	}
	m3, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u2.ID, Name: "host-c"})
	if err != nil {
		t.Fatalf("create m3: %v", err)
	}

	tok1 := "tok-host-a-secret"
	tok2 := "tok-host-b-secret"
	tok3 := "tok-host-c-secret"
	for _, tc := range []struct {
		mid int64
		tok string
	}{
		{m1.ID, tok1},
		{m2.ID, tok2},
		{m3.ID, tok3},
	} {
		if _, err := machineRepo.CreateMachineToken(ctx, domain.MachineToken{
			MachineID: tc.mid,
			TokenHash: app.SHA256Hex(tc.tok),
		}); err != nil {
			t.Fatalf("create machine token: %v", err)
		}
	}

	// Create UI session cookie for u1.
	uiRawTok := "ui-session-owner-one-token"
	if err := authRepo.CreateUISession(ctx, domain.UISession{
		UserID:    u1.ID,
		TokenHash: app.SHA256Hex(uiRawTok),
		ExpiresAt: clk.Now().Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("create ui session: %v", err)
	}

	doJSON := func(method, path string, body any, headers map[string]string, cookie string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode body: %v", err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:1234"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
			req.Header.Set("X-Agora-Interface", "1")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	// 1. Probe never-measured accounts -> next_read_at must be null (allow immediate read).
	rec, body := doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider": "anthropic", "label": "Claude Pro", "type": "subscription",
				"identifier": "anthropic:org1:acc1", "deferred": true, "request": true,
			},
			{
				"provider": "zai", "label": "Z.AI", "type": "subscription",
				"identifier": "zai:org1:acc1", "deferred": true, "request": true,
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("probe PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}
	tas := body["tool_accounts"].([]any)
	if len(tas) != 2 {
		t.Fatalf("expected 2 tool_accounts, got %d", len(tas))
	}
	if tas[0].(map[string]any)["next_read_at"] != nil {
		t.Fatalf("expected null next_read_at on first probe, got %v", tas[0].(map[string]any)["next_read_at"])
	}

	// 2. Second machine probing during the 2m slot receives slot end (+2m), not null.
	clk.now = clk.now.Add(10 * time.Second)
	rec, body = doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider": "anthropic", "label": "Claude Pro", "type": "subscription",
				"identifier": "anthropic:org1:acc1", "deferred": true, "request": true,
			},
		},
	}, map[string]string{"X-Agora-Token": tok2}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("host-b probe status=%d body=%s", rec.Code, rec.Body.String())
	}
	slotEndStr, _ := body["tool_accounts"].([]any)[0].(map[string]any)["next_read_at"].(string)
	if slotEndStr == "" {
		t.Fatalf("expected non-empty slot end for host-b, got %v", body)
	}

	// 3. Host A pushes real quotas (including legacy 'semaine' window name) -> normalized to 'week'.
	tMeasure := clk.now
	rec, body = doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider": "anthropic", "label": "Claude Pro", "type": "subscription",
				"identifier": "anthropic:org1:acc1", "reliability": "official",
				"quotas": []map[string]any{
					{"scope": "", "window": "5h", "utilization": 22.0},
					{"scope": "", "window": "semaine", "utilization": 45.0},
				},
			},
			{
				"provider": "zai", "label": "Z.AI", "type": "subscription",
				"identifier": "zai:org1:acc1", "reliability": "observed",
				"quotas": []map[string]any{
					{"scope": "", "window": "5h", "utilization": 30.0},
				},
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("real PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}
	tas = body["tool_accounts"].([]any)
	anthNextStr, _ := tas[0].(map[string]any)["next_read_at"].(string)
	anthNext, err := time.Parse(time.RFC3339Nano, anthNextStr)
	if err != nil || !anthNext.Equal(tMeasure.Add(30*time.Minute)) {
		t.Fatalf("anthropic next_read_at = %q, want %v", anthNextStr, tMeasure.Add(30*time.Minute))
	}

	// 4. 10 minutes later, host A sends deferred=true, request=false for anthropic:
	//    next_read_at MUST stay at tMeasure+30m (NOT advance to now+30m = tMeasure+40m!).
	clk.now = tMeasure.Add(10 * time.Minute)
	rec, body = doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider": "anthropic", "label": "Claude Pro", "type": "subscription",
				"identifier": "anthropic:org1:acc1", "deferred": true, "request": false,
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("deferred PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}
	anthNext2Str, _ := body["tool_accounts"].([]any)[0].(map[string]any)["next_read_at"].(string)
	anthNext2, err := time.Parse(time.RFC3339Nano, anthNext2Str)
	if err != nil || !anthNext2.Equal(tMeasure.Add(30*time.Minute)) {
		t.Fatalf("deferred push starved anthropic: next_read_at = %q, want %v", anthNext2Str, tMeasure.Add(30*time.Minute))
	}

	// 5. Insert a stale legacy 'semaine' row alongside the fresher 'week' row directly in PG,
	//    and verify GET /api/v3/ui/quotas deduplicates them keeping the freshest 'week' row.
	anthID := int64(tas[0].(map[string]any)["id"].(float64))
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, measured_at, source, reliability, machine)
		VALUES ($1, '', 'semaine', 12.0, $2, 'legacy', 'official', 'host-a')
	`, anthID, tMeasure.Add(-2*time.Hour)); err != nil {
		t.Fatalf("insert legacy semaine row: %v", err)
	}

	rec, uiBody := doJSON(http.MethodGet, "/api/v3/ui/quotas", nil, nil, uiRawTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/quotas status=%d body=%s", rec.Code, rec.Body.String())
	}
	uiAccs := uiBody["tool_accounts"].([]any)
	var foundAnth map[string]any
	for _, raw := range uiAccs {
		m := raw.(map[string]any)
		if m["provider"] == "anthropic" {
			foundAnth = m
			break
		}
	}
	if foundAnth == nil {
		t.Fatalf("anthropic account missing from /api/v3/ui/quotas: %v", uiBody)
	}
	qList := foundAnth["quotas"].([]any)
	weekCount := 0
	for _, rawQ := range qList {
		qm := rawQ.(map[string]any)
		if qm["window"] == "week" {
			weekCount++
			if qm["utilization"].(float64) != 45.0 {
				t.Fatalf("expected freshest week utilization 45.0, got %v", qm["utilization"])
			}
			if qm["official"] != true {
				t.Fatalf("expected official=true, got %v", qm["official"])
			}
		}
	}
	if weekCount != 1 {
		t.Fatalf("expected exactly 1 deduplicated week window, got %d (%v)", weekCount, qList)
	}
	qr := foundAnth["quota_readable"].(map[string]any)
	if qr["state"] != "yes" {
		t.Fatalf("expected quota_readable.state=yes, got %v", qr)
	}

	// 6. Test GET /api/v3/sessions/{session_id}/capabilities.
	a1, err := sessionRepo.GetOrCreateAgent(ctx, m1.ID, "claude-code", "claude", "agora", clk.now)
	if err != nil {
		t.Fatalf("create a1: %v", err)
	}
	s1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: a1.ID, Code: "cap01", Adapter: "claude-code", WakeMode: "push",
		StartedAt: clk.now, LastSeenAt: clk.now,
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	a3, err := sessionRepo.GetOrCreateAgent(ctx, m3.ID, "gemini", "gemini", "other", clk.now)
	if err != nil {
		t.Fatalf("create a3: %v", err)
	}
	s3, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: a3.ID, Code: "cap03", Adapter: "gemini", WakeMode: "push",
		StartedAt: clk.now, LastSeenAt: clk.now,
	})
	if err != nil {
		t.Fatalf("create s3: %v", err)
	}

	// Session actor reads its own capabilities -> 200 with full sheet shape.
	rec, capBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/capabilities", s1.ID), nil, map[string]string{
		"X-Agora-Token":   tok1,
		"X-Agora-Session": fmt.Sprintf("%d", s1.ID),
	}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/sessions/%d/capabilities status=%d body=%s", s1.ID, rec.Code, rec.Body.String())
	}
	if int64(capBody["session_id"].(float64)) != s1.ID {
		t.Fatalf("session_id = %v, want %d", capBody["session_id"], s1.ID)
	}
	if capBody["handle"] != "claude@host-a" {
		t.Fatalf("handle = %v, want claude@host-a", capBody["handle"])
	}
	if _, ok := capBody["capabilities"].(map[string]any); !ok {
		t.Fatalf("expected capabilities map, got %v", capBody["capabilities"])
	}
	if _, ok := capBody["launched"].([]any); !ok {
		t.Fatalf("expected launched array, got %v", capBody["launched"])
	}
	if capBody["quota"] == nil {
		t.Fatalf("expected quota summary for anthropic session, got nil")
	}

	// Another user's session returns 404 (no enumeration).
	rec, _ = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/capabilities", s3.ID), nil, map[string]string{
		"X-Agora-Token":   tok1,
		"X-Agora-Session": fmt.Sprintf("%d", s1.ID),
	}, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign session capabilities status=%d, want 404", rec.Code)
	}

	// Unknown session returns 404.
	rec, _ = doJSON(http.MethodGet, "/api/v3/sessions/999999/capabilities", nil, map[string]string{
		"X-Agora-Token":   tok1,
		"X-Agora-Session": fmt.Sprintf("%d", s1.ID),
	}, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session capabilities status=%d, want 404", rec.Code)
	}
}

func TestPutConnectorToolAccountsPersistsDeclaration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	clk := &quotasTestClock{now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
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
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		Content:       contentSvc,
		UI:            uiSvc,
		DB:            pool,
		Clock:         clk,
		Logger:        logger,
	})

	u1, err := authRepo.CreateUser(ctx, domain.User{Login: "decl_owner", Email: "decl@example.com", DisplayName: "Decl Owner"})
	if err != nil {
		t.Fatalf("create u1: %v", err)
	}
	m1, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u1.ID, Name: "host-a"})
	if err != nil {
		t.Fatalf("create m1: %v", err)
	}
	m2, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u1.ID, Name: "host-b"})
	if err != nil {
		t.Fatalf("create m2: %v", err)
	}
	tok1 := "tok-decl-host-a"
	tok2 := "tok-decl-host-b"
	for _, tc := range []struct {
		mid int64
		tok string
	}{{m1.ID, tok1}, {m2.ID, tok2}} {
		if _, err := machineRepo.CreateMachineToken(ctx, domain.MachineToken{
			MachineID: tc.mid,
			TokenHash: app.SHA256Hex(tc.tok),
		}); err != nil {
			t.Fatalf("create machine token: %v", err)
		}
	}
	uiTok := "ui-session-decl-owner"
	if err := authRepo.CreateUISession(ctx, domain.UISession{
		UserID:    u1.ID,
		TokenHash: app.SHA256Hex(uiTok),
		ExpiresAt: clk.Now().Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("create ui session: %v", err)
	}

	doJSON := func(method, path string, body any, headers map[string]string, cookie string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode body: %v", err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:1234"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
			req.Header.Set("X-Agora-Interface", "1")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	findAccount := func(body map[string]any, provider string) map[string]any {
		t.Helper()
		for _, raw := range body["tool_accounts"].([]any) {
			m := raw.(map[string]any)
			if m["provider"] == provider {
				return m
			}
		}
		return nil
	}

	// Pre-seed a bare account row created before the fix (capabilities = NULL).
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities)
		VALUES ($1, 'legacyprov', 'Legacy Account', 'subscription', 'legacyprov:org1:acc1', NULL)
	`, u1.ID); err != nil {
		t.Fatalf("seed legacy account: %v", err)
	}

	// 1. host-a pushes a new unmeasured account and repairs the pre-existing NULL-capabilities account.
	rec, _ := doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider":       "xai",
				"provider_label": "xAI",
				"label":          "xAI Personal",
				"type":           "subscription",
				"tools":          []string{"grok-build"},
				"identifier":     "xai:org1:acc1",
				"state":          "confirmed",
				"contract":       "agora/capabilities/v1",
				"present":        map[string]any{},
				"missing":        map[string]any{"agora/account.quota.read": "not supported"},
				"error":          "not supported",
			},
			{
				"provider":       "legacyprov",
				"provider_label": "Legacy Provider",
				"label":          "Legacy Account",
				"type":           "subscription",
				"tools":          []string{"codex"},
				"identifier":     "legacyprov:org1:acc1",
				"state":          "detected",
				"contract":       "agora/capabilities/v1",
				"present":        map[string]any{},
				"missing":        map[string]any{},
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("host-a PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}

	// A first declaration auto-confirms the account on the pushing machine.
	var legacyDecidedBy string
	if err := pool.QueryRow(ctx, `
		SELECT decided_by FROM inventory_choices
		WHERE machine_id = $1 AND kind = 'tool_account' AND key = 'legacyprov:org1:acc1'
	`, m1.ID).Scan(&legacyDecidedBy); err != nil {
		t.Fatalf("read auto-confirmed legacy choice: %v", err)
	}
	if legacyDecidedBy != "auto" {
		t.Fatalf("legacy choice decided_by = %q, want auto", legacyDecidedBy)
	}

	// 2. GET /api/v3/machines exposes host-a for both accounts and hides internal keys from declaration.
	rec, machBody := doJSON(http.MethodGet, "/api/v3/machines", nil, nil, uiTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/machines status=%d body=%s", rec.Code, rec.Body.String())
	}
	xaiAcc := findAccount(machBody, "xai")
	if xaiAcc == nil {
		t.Fatalf("xai account missing from GET /api/v3/machines: %v", machBody)
	}
	if xaiAcc["provider_label"] != "xAI" {
		t.Fatalf("xai provider_label = %v, want xAI", xaiAcc["provider_label"])
	}
	xaiMachines := xaiAcc["machines"].([]any)
	if len(xaiMachines) != 1 {
		t.Fatalf("xai machines = %v, want 1 entry", xaiMachines)
	}
	hmA := xaiMachines[0].(map[string]any)
	if hmA["machine"] != "host-a" || hmA["state"] != "confirmed" || hmA["error"] != "not supported" {
		t.Fatalf("unexpected host-a entry: %v", hmA)
	}
	legacyAccFirst := findAccount(machBody, "legacyprov")
	if legacyAccFirst == nil {
		t.Fatalf("legacyprov account missing from first GET /api/v3/machines: %v", machBody)
	}
	if lmf := legacyAccFirst["machines"].([]any)[0].(map[string]any); lmf["state"] != "confirmed" {
		t.Fatalf("legacyprov auto-confirmed state = %v, want confirmed", lmf["state"])
	}
	toolAccountID := int64(xaiAcc["id"].(float64))
	choiceRec, _ := doJSON(http.MethodPost, "/api/v3/ui/machines/choices", map[string]any{
		"machine_id": m1.ID, "state": "excluded", "kind": "tool_account", "tool_account_id": toolAccountID,
	}, nil, uiTok)
	if choiceRec.Code != http.StatusOK {
		t.Fatalf("POST tool account choice status=%d body=%s", choiceRec.Code, choiceRec.Body.String())
	}
	var storedChoiceKey, accountKey string
	if err := pool.QueryRow(ctx, `SELECT key FROM inventory_choices WHERE machine_id = $1 AND kind = 'tool_account' AND state = 'excluded'`, m1.ID).Scan(&storedChoiceKey); err != nil {
		t.Fatalf("read stored tool account choice key: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT key FROM tool_accounts WHERE id = $1`, toolAccountID).Scan(&accountKey); err != nil {
		t.Fatalf("read tool account key: %v", err)
	}
	if storedChoiceKey != accountKey {
		t.Fatalf("stored tool account choice key = %q, want canonical key %q", storedChoiceKey, accountKey)
	}
	rec, machBody = doJSON(http.MethodGet, "/api/v3/machines", nil, nil, uiTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/machines after tool account choice status=%d body=%s", rec.Code, rec.Body.String())
	}
	xaiAcc = findAccount(machBody, "xai")
	if xaiAcc == nil || len(xaiAcc["machines"].([]any)) != 1 || xaiAcc["machines"].([]any)[0].(map[string]any)["state"] != "excluded" {
		t.Fatalf("GET /api/v3/machines did not apply tool account choice: %v", xaiAcc)
	}
	var legacyAccountID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM tool_accounts WHERE owner_user_id = $1 AND provider = 'legacyprov'`, u1.ID).Scan(&legacyAccountID); err != nil {
		t.Fatalf("read legacy tool account id: %v", err)
	}
	// Drop the auto-confirmed canonical choice so the legacy numeric fallback stays covered.
	if _, err := pool.Exec(ctx, `
		DELETE FROM inventory_choices WHERE machine_id = $1 AND kind = 'tool_account' AND key = 'legacyprov:org1:acc1'
	`, m1.ID); err != nil {
		t.Fatalf("delete canonical legacy choice: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_by)
		VALUES ($1, 'tool_account', $2, 'excluded', 'legacy-test')
	`, m1.ID, fmt.Sprint(legacyAccountID)); err != nil {
		t.Fatalf("seed legacy numeric tool account choice: %v", err)
	}
	rec, machBody = doJSON(http.MethodGet, "/api/v3/machines", nil, nil, uiTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/machines after legacy choice status=%d body=%s", rec.Code, rec.Body.String())
	}
	legacyAcc := findAccount(machBody, "legacyprov")
	if legacyAcc == nil || len(legacyAcc["machines"].([]any)) != 1 || legacyAcc["machines"].([]any)[0].(map[string]any)["state"] != "excluded" {
		t.Fatalf("GET /api/v3/machines did not apply legacy numeric tool account choice: %v", legacyAcc)
	}

	// Re-declaring an account excluded through its legacy numeric ID never overwrites the exclusion.
	rec, _ = doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider":       "legacyprov",
				"provider_label": "Legacy Provider",
				"label":          "Legacy Account",
				"type":           "subscription",
				"tools":          []string{"codex"},
				"identifier":     "legacyprov:org1:acc1",
				"state":          "detected",
				"contract":       "agora/capabilities/v1",
				"present":        map[string]any{},
				"missing":        map[string]any{},
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy re-push status=%d body=%s", rec.Code, rec.Body.String())
	}
	var legacyChoiceState string
	if err := pool.QueryRow(ctx, `SELECT state FROM inventory_choices WHERE machine_id = $1 AND kind = 'tool_account' AND key = $2`, m1.ID, fmt.Sprint(legacyAccountID)).Scan(&legacyChoiceState); err != nil {
		t.Fatalf("read legacy numeric choice after re-push: %v", err)
	}
	if legacyChoiceState != "excluded" {
		t.Fatalf("legacy numeric choice state = %q after re-push, want excluded", legacyChoiceState)
	}
	if tools := hmA["tools"].([]any); len(tools) != 1 || tools[0] != "grok-build" {
		t.Fatalf("host-a tools = %v, want [grok-build]", tools)
	}
	if hmA["seen_at"] == nil || hmA["seen_at"] == "" {
		t.Fatalf("expected host-a seen_at to be set, got %v", hmA["seen_at"])
	}
	qr := xaiAcc["quota_readable"].(map[string]any)
	if qr["state"] != "no" || qr["reason"] != "not supported" || qr["code"] != "unmeasured" {
		t.Fatalf("xai quota_readable = %v, want state=no code=unmeasured reason='not supported'", qr)
	}
	decl := xaiAcc["declaration"].(map[string]any)
	for _, forbidden := range []string{"machines", "postes", "backoff", "recul", "identifier", "identifiant"} {
		if _, leaked := decl[forbidden]; leaked {
			t.Fatalf("declaration leaked internal key %q: %v", forbidden, decl)
		}
	}
	if decl["contract"] != "agora/capabilities/v1" {
		t.Fatalf("declaration.contract = %v, want agora/capabilities/v1", decl["contract"])
	}

	legacyAcc = findAccount(machBody, "legacyprov")
	if legacyAcc == nil {
		t.Fatalf("legacyprov account missing from GET /api/v3/machines")
	}
	if lm := legacyAcc["machines"].([]any); len(lm) != 1 || lm[0].(map[string]any)["machine"] != "host-a" {
		t.Fatalf("legacy account not repaired on first push: machines = %v", lm)
	}

	// 3. GET /api/v3/ui/quotas also lists host-a in machines.
	rec, uiQuotas := doJSON(http.MethodGet, "/api/v3/ui/quotas", nil, nil, uiTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/quotas status=%d body=%s", rec.Code, rec.Body.String())
	}
	xaiUI := findAccount(uiQuotas, "xai")
	if xaiUI == nil {
		t.Fatalf("xai account missing from GET /api/v3/ui/quotas")
	}
	if um := xaiUI["machines"].([]any); len(um) != 1 || um[0].(map[string]any)["machine"] != "host-a" {
		t.Fatalf("GET /api/v3/ui/quotas machines = %v, want [host-a]", um)
	}

	// 4. host-b pushes the same xai account with plan and rate-limit error -> preserves host-a and records backoff.
	clk.now = clk.now.Add(2 * time.Minute)
	rec, _ = doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider":       "xai",
				"provider_label": "xAI",
				"label":          "xAI Personal",
				"type":           "subscription",
				"tools":          []string{"grok-build"},
				"identifier":     "xai:org1:acc1",
				"state":          "confirmed",
				"plan":           "pro",
				"error":          "too many requests (429)",
			},
		},
	}, map[string]string{"X-Agora-Token": tok2}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("host-b PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. host-a sends a deferred push -> keeps both machines, plan, and backoff.
	clk.now = clk.now.Add(1 * time.Minute)
	rec, deferBody := doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider":   "xai",
				"label":      "xAI Personal",
				"type":       "subscription",
				"tools":      []string{"grok-build"},
				"identifier": "xai:org1:acc1",
				"state":      "confirmed",
				"deferred":   true,
			},
		},
	}, map[string]string{"X-Agora-Token": tok1}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("host-a deferred PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	if deferBody["tool_accounts"].([]any)[0].(map[string]any)["next_read_at"] == nil {
		t.Fatalf("expected backoff next_read_at to be preserved after deferred push, got %v", deferBody)
	}

	rec, machBody = doJSON(http.MethodGet, "/api/v3/machines", nil, nil, uiTok)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/machines status=%d body=%s", rec.Code, rec.Body.String())
	}
	xaiAcc = findAccount(machBody, "xai")
	if xaiAcc["plan"] != "pro" {
		t.Fatalf("xai plan = %v, want pro", xaiAcc["plan"])
	}
	xaiMachines = xaiAcc["machines"].([]any)
	if len(xaiMachines) != 2 {
		t.Fatalf("expected 2 machines after host-b push, got %v", xaiMachines)
	}
	if xaiMachines[0].(map[string]any)["machine"] != "host-a" || xaiMachines[1].(map[string]any)["machine"] != "host-b" {
		t.Fatalf("unexpected machines order/names: %v", xaiMachines)
	}
	// host-a stays excluded: a re-declaration through the canonical key never overwrites the choice.
	if st := xaiMachines[0].(map[string]any)["state"]; st != "excluded" {
		t.Fatalf("host-a state = %v after re-declaration, want excluded", st)
	}
	decl = xaiAcc["declaration"].(map[string]any)
	if _, leaked := decl["backoff"]; leaked {
		t.Fatalf("declaration leaked backoff: %v", decl)
	}
	if _, leaked := decl["machines"]; leaked {
		t.Fatalf("declaration leaked machines: %v", decl)
	}
}

func TestQuotaReadableStructuredCodesParity(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	clk := &quotasTestClock{now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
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
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	uiSvc := app.NewUIService(uiRepo, clk, "test")
	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test", Auth: authSvc, Enrollment: enrollSvc, Machines: machineSvc,
		Sessions: sessionSvc, Messaging: msgSvc, Orchestration: orchSvc, Content: contentSvc,
		UI: uiSvc, DB: pool, Clock: clk, Logger: logger,
	})

	u1, err := authRepo.CreateUser(ctx, domain.User{Login: "qr_owner", Email: "qr@example.com", DisplayName: "QR Owner"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	m1, err := machineRepo.CreateMachine(ctx, domain.Machine{OwnerUserID: u1.ID, Name: "host-qr"})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	machTok := "tok-host-qr-secret"
	if _, err := machineRepo.CreateMachineToken(ctx, domain.MachineToken{MachineID: m1.ID, TokenHash: app.SHA256Hex(machTok)}); err != nil {
		t.Fatalf("create machine token: %v", err)
	}
	uiTok := "ui-session-qr-token"
	if err := authRepo.CreateUISession(ctx, domain.UISession{UserID: u1.ID, TokenHash: app.SHA256Hex(uiTok), ExpiresAt: clk.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatalf("create ui session: %v", err)
	}

	doJSON := func(method, path string, body any, headers map[string]string, cookie string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:1234"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
			req.Header.Set("X-Agora-Interface", "1")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	// Push xAI (unmeasured) and OpenAI Codex (no_recent_rate_limit).
	rec, _ := doJSON(http.MethodPut, "/api/v3/connector/tool-accounts", map[string]any{
		"tool_accounts": []map[string]any{
			{
				"provider": "xai", "label": "xAI", "type": "subscription", "identifier": "xai:user:qr1",
				"state": "confirmed", "present": map[string]any{},
				"missing":       map[string]any{"agora/account.quota.read": "adapter xai does not implement lire_quotas()"},
				"missing_codes": map[string]string{"agora/account.quota.read": "unmeasured"},
				"error":         "adapter xai does not implement lire_quotas()",
				"error_code":    "unmeasured",
			},
			{
				"provider": "openai", "label": "Codex", "type": "subscription", "identifier": "openai:user:qr1",
				"state": "confirmed", "present": map[string]any{},
				"missing":       map[string]any{"agora/account.quota.read": "no recent Codex session rate limit reported"},
				"missing_codes": map[string]string{"agora/account.quota.read": "no_recent_rate_limit"},
				"error":         "no recent Codex session rate limit reported",
				"error_code":    "no_recent_rate_limit",
			},
		},
	}, map[string]string{"X-Agora-Token": machTok}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tool-accounts status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Seed a fresh observed 100% 429 window on xAI AND an unmeasured orphan account (no_machine).
	var xaiID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM tool_accounts WHERE owner_user_id = $1 AND provider = 'xai'`, u1.ID).Scan(&xaiID); err != nil {
		t.Fatalf("select xai id: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, measured_at, source, reliability, machine)
		VALUES ($1, '', '429', 100, $2, 'turn_refusal', 'observed', 'host-qr')
	`, xaiID, clk.Now().Add(-2*time.Minute)); err != nil {
		t.Fatalf("insert observed xai 429 window: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities)
		VALUES ($1, 'anthropic', 'Orphan', 'subscription', 'anthropic:orphan:1', '{}'::jsonb)
	`, u1.ID); err != nil {
		t.Fatalf("insert orphan account: %v", err)
	}

	findAcc := func(body map[string]any, prov string) map[string]any {
		for _, raw := range body["tool_accounts"].([]any) {
			m := raw.(map[string]any)
			if m["provider"] == prov {
				return m
			}
		}
		return nil
	}

	for _, ep := range []string{"/api/v3/ui/quotas", "/api/v3/machines"} {
		rec, body := doJSON(http.MethodGet, ep, nil, nil, uiTok)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", ep, rec.Code, rec.Body.String())
		}
		xaiAcc := findAcc(body, "xai")
		qr := xaiAcc["quota_readable"].(map[string]any)
		if qr["state"] != "no" || qr["code"] != "unmeasured" {
			t.Fatalf("%s xai quota_readable = %v, want state=no code=unmeasured", ep, qr)
		}
		if mErrCode := xaiAcc["machines"].([]any)[0].(map[string]any)["error_code"]; mErrCode != "unmeasured" {
			t.Fatalf("%s xai machines[0].error_code = %v, want unmeasured", ep, mErrCode)
		}

		codexAcc := findAcc(body, "openai")
		cqr := codexAcc["quota_readable"].(map[string]any)
		if cqr["state"] != "no" || cqr["code"] != "no_recent_rate_limit" {
			t.Fatalf("%s codex quota_readable = %v, want state=no code=no_recent_rate_limit", ep, cqr)
		}
		if mErrCode := codexAcc["machines"].([]any)[0].(map[string]any)["error_code"]; mErrCode != "no_recent_rate_limit" {
			t.Fatalf("%s codex machines[0].error_code = %v, want no_recent_rate_limit", ep, mErrCode)
		}

		orphanAcc := findAcc(body, "anthropic")
		oqr := orphanAcc["quota_readable"].(map[string]any)
		if oqr["state"] != "no" || oqr["code"] != "no_machine" {
			t.Fatalf("%s orphan quota_readable = %v, want state=no code=no_machine", ep, oqr)
		}
	}
}

func TestUIQuotasOmitsElapsedResetWindows(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	clk := &quotasTestClock{now: time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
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
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, nil, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test", Auth: authSvc, Enrollment: enrollSvc, Machines: machineSvc,
		Sessions: sessionSvc, Messaging: msgSvc, Orchestration: orchSvc,
		Content: contentSvc, UI: uiSvc, DB: pool, Clock: clk, Logger: logger,
	})

	u1, err := authRepo.CreateUser(ctx, domain.User{Login: "elapsed_owner", Email: "elapsed@example.com", DisplayName: "Elapsed Owner"})
	if err != nil {
		t.Fatalf("create u1: %v", err)
	}

	uiTok := "ui-session-elapsed-owner"
	if err := authRepo.CreateUISession(ctx, domain.UISession{
		UserID:    u1.ID,
		TokenHash: app.SHA256Hex(uiTok),
		ExpiresAt: clk.Now().Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("create ui session: %v", err)
	}

	var accID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'xai', 'Elapsed', 'subscription', 'xai:org1:acc1')
		RETURNING id
	`, u1.ID).Scan(&accID); err != nil {
		t.Fatalf("insert tool account: %v", err)
	}

	// Three windows on the same account: one reset two hours ago and still
	// pinned at 100% (must be omitted), one active reset, one without a reset.
	rows := []struct {
		window   string
		util     float64
		resetsAt any
	}{
		{"week", 100.0, clk.Now().Add(-2 * time.Hour)},
		{"5h", 16.0, clk.Now().Add(3 * time.Hour)},
		{"day", 40.0, nil},
	}
	for _, r := range rows {
		if _, err := pool.Exec(ctx, `
			INSERT INTO quotas (tool_account_id, scope, window_name, utilization, resets_at, measured_at, source, reliability)
			VALUES ($1, '', $2, $3, $4, $5, 'connector', 'observed')
		`, accID, r.window, r.util, r.resetsAt, clk.Now().Add(-30*time.Minute)); err != nil {
			t.Fatalf("insert quota %s: %v", r.window, err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/quotas", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.AddCookie(&http.Cookie{Name: "odea_interface", Value: uiTok})
	req.Header.Set("X-Agora-Interface", "1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/quotas status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)

	accs := body["tool_accounts"].([]any)
	if len(accs) != 1 {
		t.Fatalf("expected 1 tool account, got %d", len(accs))
	}
	qList := accs[0].(map[string]any)["quotas"].([]any)
	got := make(map[string]float64)
	for _, rawQ := range qList {
		qm := rawQ.(map[string]any)
		util, _ := qm["utilization"].(float64)
		got[qm["window"].(string)] = util
	}
	if _, ok := got["week"]; ok {
		t.Fatalf("elapsed-reset week window (resets_at <= now) must be omitted, got %v", got)
	}
	if got["5h"] != 16.0 {
		t.Fatalf("active 5h window must be kept at 16.0, got %v", got)
	}
	if got["day"] != 40.0 {
		t.Fatalf("window without resets_at must be kept at 40.0, got %v", got)
	}
}
