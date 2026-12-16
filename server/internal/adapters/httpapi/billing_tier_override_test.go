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

func TestToolAccountBillingTierOverridePG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 13, 18, 30, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-override")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-override")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-override",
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

	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org Override",
		"personal_code":     "owner-secret-code-9999",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "odea_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	opHeaders := map[string]string{"Cookie": cookieHeader, "X-Agora-Interface": "1"}

	var ownerID, paidID, localID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerID); err != nil {
		t.Fatalf("lookup owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'anthropic', 'Claude Pro', 'subscription', 'paid', 'anthropic:pro')
		RETURNING id
	`, ownerID).Scan(&paidID); err != nil {
		t.Fatalf("seed paid account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, key)
		VALUES ($1, 'local-llm', 'Local GPU', 'local', 'local', 'local:gpu')
		RETURNING id
	`, ownerID).Scan(&localID); err != nil {
		t.Fatalf("seed local account: %v", err)
	}

	paidPath := "/api/v3/ui/tool-accounts/" + strconv.FormatInt(paidID, 10) + "/billing-tier"
	localPath := "/api/v3/ui/tool-accounts/" + strconv.FormatInt(localID, 10) + "/billing-tier"

	// 1. Invalid override values are rejected with 422.
	for _, payload := range []map[string]any{
		{},
		{"billing_tier_override": "local"},
		{"billing_tier_override": "enterprise"},
	} {
		resp, body := rtJSON(t, srv, http.MethodPost, paidPath, payload, opHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("payload %v status=%d body=%s, want 422", payload, resp.StatusCode, string(body))
		}
	}

	// 2. Local accounts are protected and return 409 local_billing_tier_protected.
	locResp, locBody := rtJSON(t, srv, http.MethodPost, localPath, map[string]any{"billing_tier_override": "free"}, opHeaders)
	if locResp.StatusCode != http.StatusConflict {
		t.Fatalf("local override status=%d body=%s, want 409", locResp.StatusCode, string(locBody))
	}
	if !strings.Contains(string(locBody), string(domain.CodeLocalBillingTierProtected)) {
		t.Fatalf("expected %s in 409 body, got %s", domain.CodeLocalBillingTierProtected, string(locBody))
	}

	// 3. Switch paid account to 'free': returns effective_billing_tier='free' and logs to audit_log.
	resp, body := rtJSON(t, srv, http.MethodPost, paidPath, map[string]any{"billing_tier_override": "free"}, opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set free status=%d body=%s", resp.StatusCode, string(body))
	}
	var out struct {
		AccountID             int64   `json:"account_id"`
		BillingTier           string  `json:"billing_tier"`
		DetectedBillingTier   string  `json:"detected_billing_tier"`
		BillingTierOverride   *string `json:"billing_tier_override"`
		EffectiveBillingTier  string  `json:"effective_billing_tier"`
		BillingTierOverrideAt *string `json:"billing_tier_override_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if out.AccountID != paidID || out.BillingTier != "free" || out.DetectedBillingTier != "paid" ||
		out.BillingTierOverride == nil || *out.BillingTierOverride != "free" ||
		out.EffectiveBillingTier != "free" || out.BillingTierOverrideAt == nil {
		t.Fatalf("unexpected override response: %+v", out)
	}

	var auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_log
		WHERE action = 'tool_account.billing_tier_override'
		  AND object_type = 'tool_account'
		  AND object_id = $1
		  AND details->>'override' = 'free'
		  AND details->>'effective_tier' = 'free'
	`, paidID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("audit_log count=%d err=%v, want 1", auditCount, err)
	}

	// 4. UpsertToolAccount (connector sync) never overwrites billing_tier_override.
	if _, err := orchRepo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: ownerID,
		Provider:    "anthropic",
		Label:       "Claude Pro",
		Type:        domain.AccountTypeSubscription,
		BillingTier: domain.BillingTierPaid,
		Key:         "anthropic:pro",
	}); err != nil {
		t.Fatalf("UpsertToolAccount: %v", err)
	}

	// 5. GET /api/v3/ui/tool-accounts, GET /api/v3/machines, and GET /api/v3/ui/quotas all expose
	//    billing_tier_override='free' and effective_billing_tier='free' (and billing_tier='free').
	for _, endpoint := range []string{"/api/v3/ui/tool-accounts", "/api/v3/machines", "/api/v3/ui/quotas"} {
		getResp, getBody := rtJSON(t, srv, http.MethodGet, endpoint, nil, opHeaders)
		if getResp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", endpoint, getResp.StatusCode, string(getBody))
		}
		s := string(getBody)
		if !strings.Contains(s, `"billing_tier_override":"free"`) || !strings.Contains(s, `"effective_billing_tier":"free"`) {
			t.Fatalf("GET %s missing override/effective fields: %s", endpoint, s)
		}
	}

	// 6. The strict 2-state choice refuses a null override; setting "paid" back restores
	// the paid tier and writes another audit_log row.
	resetResp, resetBody := rtJSON(t, srv, http.MethodPost, paidPath, map[string]any{"billing_tier_override": nil}, opHeaders)
	if resetResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("null override status=%d body=%s, want 422", resetResp.StatusCode, string(resetBody))
	}
	paidResp, paidBody := rtJSON(t, srv, http.MethodPost, paidPath, map[string]any{"billing_tier_override": "paid"}, opHeaders)
	if paidResp.StatusCode != http.StatusOK {
		t.Fatalf("set paid status=%d body=%s", paidResp.StatusCode, string(paidBody))
	}
	if !strings.Contains(string(paidBody), `"effective_billing_tier":"paid"`) {
		t.Fatalf("unexpected paid response: %s", string(paidBody))
	}
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_log
		WHERE action = 'tool_account.billing_tier_override' AND object_id = $1
	`, paidID).Scan(&auditCount); err != nil || auditCount != 2 {
		t.Fatalf("total audit_log count=%d err=%v, want 2", auditCount, err)
	}
}
