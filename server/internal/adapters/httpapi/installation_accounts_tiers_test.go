package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func TestInstallationAccountsTiersAndParallelGuardrailPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-tiers")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-tiers")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-tiers",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     eph,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	// Setup operator and enroll one machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org Tiers",
		"personal_code":     "owner-secret-code-9999",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "agora_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	opHeaders := map[string]string{"Cookie": cookieHeader, "X-Agora-Interface": "1"}

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/start", map[string]any{
		"machine": "host-tiers",
		"account": "owner",
		"kind":    "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", enrResp.StatusCode, string(enrBody))
	}
	var enrOut struct {
		UserCode   string `json:"user_code"`
		DeviceCode string `json:"device_code"`
	}
	_ = json.Unmarshal(enrBody, &enrOut)
	if resp, body := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, opHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", resp.StatusCode, string(body))
	}
	_, tokBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": enrOut.DeviceCode}, nil)
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(tokBody, &tokOut)
	machHeaders := map[string]string{"X-Agora-Token": tokOut.Token}

	// 1. Legacy single-account payload keeps working and populates installation_accounts + legacy column.
	legResp, legBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool":          "claude-code",
				"version":       "2.1.0",
				"provider":      "anthropic",
				"account_key":   "anthropic:primary",
				"account_label": "Claude Primary",
				"capabilities": map[string]any{
					"models": []string{"claude-sonnet-5-5"},
				},
			},
		},
	}, machHeaders)
	if legResp.StatusCode != http.StatusOK {
		t.Fatalf("legacy PUT installations status=%d body=%s", legResp.StatusCode, string(legBody))
	}
	var legIA int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM installation_accounts ia
		JOIN installations i ON i.id = ia.installation_id
		WHERE i.tool = 'claude-code' AND i.tool_account_id = ia.tool_account_id
	`).Scan(&legIA); err != nil || legIA != 1 {
		t.Fatalf("legacy PUT must populate installation_accounts (count=%d, err=%v)", legIA, err)
	}

	// 2. Multi-account payload on parallel-capable tool (opencode) succeeds and stores both accounts.
	multiResp, multiBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool":    "opencode",
				"version": "1.2.0",
				"accounts": []map[string]any{
					{
						"provider":      "opencode",
						"account_key":   "opencode:zen",
						"account_label": "OpenCode Zen",
						"account_type":  "subscription",
						"billing_tier":  "free",
						"models":        []string{"opencode/zen-free"},
					},
					{
						"provider":      "openrouter",
						"account_key":   "openrouter:free",
						"account_label": "OpenRouter Free",
						"account_type":  "subscription",
						"billing_tier":  "free",
						"models":        []string{domain.OpenRouterFreeRouter},
					},
				},
			},
		},
	}, machHeaders)
	if multiResp.StatusCode != http.StatusOK {
		t.Fatalf("multi-account opencode PUT status=%d body=%s", multiResp.StatusCode, string(multiBody))
	}
	var ocCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM installation_accounts ia
		JOIN installations i ON i.id = ia.installation_id
		WHERE i.tool = 'opencode'
	`).Scan(&ocCount); err != nil || ocCount != 2 {
		t.Fatalf("opencode installation_accounts count=%d err=%v, want 2", ocCount, err)
	}

	// 3. Multi-account payload on non-parallel tool (claude-code) returns 409 naming the first account.
	refResp, refBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool":    "claude-code",
				"version": "2.1.0",
				"accounts": []map[string]any{
					{
						"provider":      "anthropic",
						"account_key":   "anthropic:primary",
						"account_label": "Claude Primary",
					},
					{
						"provider":      "anthropic",
						"account_key":   "anthropic:secondary",
						"account_label": "Claude Secondary",
					},
				},
			},
		},
	}, machHeaders)
	if refResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for 2 accounts on claude-code, got %d body=%s", refResp.StatusCode, string(refBody))
	}
	if !strings.Contains(string(refBody), "Claude Primary") {
		t.Fatalf("409 response must name the already-attached account, got %s", string(refBody))
	}

	// 4. Subscription card endpoints: auto-pick toggle and preferred-tool with 409 guardrail.
	var zenID, secondaryID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM tool_accounts WHERE key = 'opencode:zen'`).Scan(&zenID); err != nil {
		t.Fatalf("lookup zen account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		SELECT owner_user_id, 'anthropic', 'Claude Backup', 'subscription', 'anthropic:backup'
		FROM tool_accounts WHERE key = 'anthropic:primary'
		RETURNING id
	`).Scan(&secondaryID); err != nil {
		t.Fatalf("seed backup account: %v", err)
	}

	apResp, apBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/tool-accounts/"+strconv.FormatInt(zenID, 10)+"/auto-pick", map[string]any{"auto_pick": true}, opHeaders)
	if apResp.StatusCode != http.StatusOK {
		t.Fatalf("auto-pick status=%d body=%s", apResp.StatusCode, string(apBody))
	}

	ptOKResp, ptOKBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/tool-accounts/"+strconv.FormatInt(zenID, 10)+"/preferred-tool", map[string]any{"preferred_tool": "opencode"}, opHeaders)
	if ptOKResp.StatusCode != http.StatusOK {
		t.Fatalf("preferred-tool opencode status=%d body=%s", ptOKResp.StatusCode, string(ptOKBody))
	}

	// Assigning secondary account to claude-code (already has Claude Primary) must return 409.
	ptRefResp, ptRefBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/tool-accounts/"+strconv.FormatInt(secondaryID, 10)+"/preferred-tool", map[string]any{"preferred_tool": "claude-code"}, opHeaders)
	if ptRefResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 assigning 2nd account to claude-code, got %d body=%s", ptRefResp.StatusCode, string(ptRefBody))
	}
	if !strings.Contains(string(ptRefBody), "Claude Primary") {
		t.Fatalf("409 response must name Claude Primary, got %s", string(ptRefBody))
	}

	// GET /api/v3/ui/tool-accounts exposes billing_tier, preferred_tool, auto_pick.
	listResp, listBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/tool-accounts", nil, opHeaders)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list tool-accounts status=%d body=%s", listResp.StatusCode, string(listBody))
	}
	if !strings.Contains(string(listBody), `"auto_pick":true`) || !strings.Contains(string(listBody), `"preferred_tool":"opencode"`) || !strings.Contains(string(listBody), `"billing_tier":"free"`) {
		t.Fatalf("expected auto_pick/preferred_tool/billing_tier in list response: %s", string(listBody))
	}
}
