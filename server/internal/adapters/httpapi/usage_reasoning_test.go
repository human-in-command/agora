package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// TestUIUsageReasoningBreakdownIntegration verifies:
//   - each minute written via PUT /api/v3/connector/activity records the
//     session's current reasoning level;
//   - changing a session's reasoning mid-life splits its usage across two
//     by_reasoning slices and two model x reasoning lines;
//   - legacy activity_minutes rows (reasoning IS NULL) fall back to the
//     session's current reasoning level.
func TestUIUsageReasoningBreakdownIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	clk := &mutableTestClock{now: time.Date(2026, 12, 13, 14, 0, 10, 0, time.UTC)}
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
		req, err := http.NewRequest(method, ts.URL+path, rdr)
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
		rawBody, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if len(rawBody) > 0 {
			_ = json.Unmarshal(rawBody, &out)
		}
		return resp, out
	}

	setupResp, setupOut := doReq(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator-reas",
		"email":             "operator-reas@example.test",
		"display_name":      "Reasoning Operator",
		"organization_name": "Reasoning Org",
		"personal_code":     "reas-secret-code-2026",
	}, nil, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupOut)
	}
	var opCookie *http.Cookie
	for _, c := range setupResp.Cookies() {
		if c.Name == "odea_interface" {
			opCookie = c
		}
	}
	if opCookie == nil {
		t.Fatalf("missing odea_interface cookie")
	}
	var opID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator-reas'`).Scan(&opID); err != nil {
		t.Fatalf("lookup operator id: %v", err)
	}

	var machID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ('box-reas-usage', 'machine', $1, now())
		RETURNING id
	`, opID).Scan(&machID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	rawMachTok := "mach-reas-secret"
	mHash := sha256.Sum256([]byte(rawMachTok))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, now(), 'bootstrap')
	`, machID, hex.EncodeToString(mHash[:])); err != nil {
		t.Fatalf("seed machine_token: %v", err)
	}
	machHeaders := map[string]string{"X-Agora-Token": rawMachTok}

	// Declare session 1 (will switch from medium -> high mid-life).
	resp, decl1 := doReq(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker-switch",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "worker-switch",
		"adapter":     "claude-code",
		"session_key": "switch-key-1",
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session 1 status=%d body=%v", resp.StatusCode, decl1)
	}
	sess1ID := int64(decl1["session_id"].(float64))

	// Declare session 2 (legacy minute with reasoning IS NULL, session reasoning = low).
	resp, decl2 := doReq(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker-legacy",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "worker-legacy",
		"adapter":     "claude-code",
		"session_key": "legacy-key-2",
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session 2 status=%d body=%v", resp.StatusCode, decl2)
	}
	sess2ID := int64(decl2["session_id"].(float64))

	// Set session 1 model/reasoning to claude-opus-4-6 / medium, session 2 to claude-opus-4-6 / low.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET model = 'claude-opus-4-6', reasoning = 'medium' WHERE id = $1`, sess1ID); err != nil {
		t.Fatalf("set sess1 reasoning medium: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET model = 'claude-opus-4-6', reasoning = 'low' WHERE id = $1`, sess2ID); err != nil {
		t.Fatalf("set sess2 reasoning low: %v", err)
	}

	// Push minute 14:00 for session 1 at medium (delta = 1000 input + 200 output = 1200 tokens).
	resp, actOut := doReq(http.MethodPut, "/api/v3/connector/activity", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": sess1ID,
				"activity":   map[string]any{"state": "working"},
				"tokens": map[string]any{
					"input": 1000, "output": 200, "cache_read": 0, "cache_write": 0, "requests": 1,
				},
			},
		},
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /connector/activity (medium) status=%d body=%v", resp.StatusCode, actOut)
	}

	// Switch session 1 to high at minute 14:02 and push +2000 input + 500 output (= 2500 tokens).
	clk.Advance(2 * time.Minute)
	if _, err := pool.Exec(ctx, `UPDATE sessions SET reasoning = 'high' WHERE id = $1`, sess1ID); err != nil {
		t.Fatalf("switch sess1 reasoning high: %v", err)
	}
	resp, actOut = doReq(http.MethodPut, "/api/v3/connector/activity", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": sess1ID,
				"activity":   map[string]any{"state": "working"},
				"tokens": map[string]any{
					"input": 3000, "output": 700, "cache_read": 0, "cache_write": 0, "requests": 3,
				},
			},
		},
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /connector/activity (high) status=%d body=%v", resp.StatusCode, actOut)
	}

	// Seed a legacy activity_minutes row (reasoning IS NULL) for session 2 (500 tokens).
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_minutes (session_id, minute, input_tokens, output_tokens, requests, reasoning)
		VALUES ($1, $2, 400, 100, 1, NULL)
	`, sess2ID, clk.Now().UTC().Truncate(time.Minute)); err != nil {
		t.Fatalf("seed legacy minute: %v", err)
	}

	// Seed session_metrics for session 1 only to verify LEFT JOIN exposes
	// context_used / context_max when present and null when absent (#473).
	if _, err := pool.Exec(ctx, `
		INSERT INTO session_metrics (session_id, context_used, context_max, measured_at)
		VALUES ($1, 120000, 200000, $2)
		ON CONFLICT (session_id) DO UPDATE
		SET context_used = EXCLUDED.context_used,
		    context_max = EXCLUDED.context_max,
		    measured_at = EXCLUDED.measured_at
	`, sess1ID, clk.Now().UTC()); err != nil {
		t.Fatalf("seed session_metrics: %v", err)
	}

	// Session 2 carries a measure without its window: the usage handler
	// resolves the model's own window from the catalog (claude-opus-4-6: 1M,
	// #1039) instead of leaving the screen to a fixed threshold.
	if _, err := pool.Exec(ctx, `
		INSERT INTO session_metrics (session_id, context_used, context_max, measured_at)
		VALUES ($1, 400000, NULL, $2)
		ON CONFLICT (session_id) DO UPDATE
		SET context_used = EXCLUDED.context_used,
		    context_max = EXCLUDED.context_max,
		    measured_at = EXCLUDED.measured_at
	`, sess2ID, clk.Now().UTC()); err != nil {
		t.Fatalf("seed session_metrics session 2: %v", err)
	}

	// Query GET /api/v3/ui/usage?window=1h and check per-session reasoning,
	// by_reasoning slices, legacy fallback, and model x reasoning breakdown.
	resp, usageOut := doReq(http.MethodGet, "/api/v3/ui/usage?window=1h", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/usage status=%d body=%v", resp.StatusCode, usageOut)
	}

	sessionsRaw, _ := usageOut["sessions"].([]any)
	if len(sessionsRaw) != 2 {
		t.Fatalf("expected 2 sessions, got %d (%v)", len(sessionsRaw), usageOut)
	}

	byID := make(map[int64]map[string]any)
	for _, raw := range sessionsRaw {
		m := raw.(map[string]any)
		byID[int64(m["id"].(float64))] = m
	}

	s1 := byID[sess1ID]
	if s1["reasoning"] != "high" {
		t.Fatalf("session 1 current reasoning = %v, want high", s1["reasoning"])
	}
	if got, ok := s1["context_used"].(float64); !ok || int64(got) != 120000 {
		t.Fatalf("session 1 context_used = %v, want 120000", s1["context_used"])
	}
	if got, ok := s1["context_max"].(float64); !ok || int64(got) != 200000 {
		t.Fatalf("session 1 context_max = %v, want 200000", s1["context_max"])
	}
	s1Slices, _ := s1["by_reasoning"].([]any)
	if len(s1Slices) != 2 {
		t.Fatalf("session 1 expected 2 by_reasoning slices, got %v", s1Slices)
	}
	sl0 := s1Slices[0].(map[string]any)
	sl1 := s1Slices[1].(map[string]any)
	if sl0["reasoning"] != "high" || int64(sl0["tokens"].(float64)) != 2500 {
		t.Fatalf("session 1 slice 0 = %v, want high / 2500", sl0)
	}
	if sl1["reasoning"] != "medium" || int64(sl1["tokens"].(float64)) != 1200 {
		t.Fatalf("session 1 slice 1 = %v, want medium / 1200", sl1)
	}

	s2 := byID[sess2ID]
	if s2["reasoning"] != "low" {
		t.Fatalf("session 2 reasoning = %v, want low", s2["reasoning"])
	}
	if got, ok := s2["context_used"].(float64); !ok || int64(got) != 400000 {
		t.Fatalf("session 2 context_used = %v, want 400000", s2["context_used"])
	}
	if got, ok := s2["context_max"].(float64); !ok || int64(got) != 1_000_000 {
		t.Fatalf("session 2 context_max = %v, want 1000000 (catalog window of claude-opus-4-6)", s2["context_max"])
	}
	s2Slices, _ := s2["by_reasoning"].([]any)
	if len(s2Slices) != 1 {
		t.Fatalf("session 2 expected 1 fallback by_reasoning slice, got %v", s2Slices)
	}
	if s2s0 := s2Slices[0].(map[string]any); s2s0["reasoning"] != "low" || int64(s2s0["tokens"].(float64)) != 500 {
		t.Fatalf("session 2 legacy fallback slice = %v, want low / 500", s2s0)
	}

	// Verify models breakdown splits claude-opus-4-6 into 3 lines: high (2500), medium (1200), low (500).
	modelsRaw, _ := usageOut["models"].([]any)
	if len(modelsRaw) != 3 {
		t.Fatalf("expected 3 model x reasoning entries, got %d (%v)", len(modelsRaw), modelsRaw)
	}
	wantModels := []struct {
		name      string
		reasoning string
		tokens    int64
	}{
		{"claude-opus-4-6", "high", 2500},
		{"claude-opus-4-6", "medium", 1200},
		{"claude-opus-4-6", "low", 500},
	}
	for i, w := range wantModels {
		got := modelsRaw[i].(map[string]any)
		if got["name"] != w.name || got["reasoning"] != w.reasoning || int64(got["tokens"].(float64)) != w.tokens {
			t.Fatalf("models[%d] = %v, want name=%s reasoning=%s tokens=%d", i, got, w.name, w.reasoning, w.tokens)
		}
	}
}
