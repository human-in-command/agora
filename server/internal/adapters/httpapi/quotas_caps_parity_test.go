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
			req.AddCookie(&http.Cookie{Name: "agora_interface", Value: cookie})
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
