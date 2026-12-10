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
	"strings"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type mutableTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *mutableTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *mutableTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestUsageDeltaActivityHistoryAndTelemetryIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	clk := &mutableTestClock{now: time.Date(2026, 12, 2, 15, 0, 10, 0, time.UTC)}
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

	// Seed platform admin operator via /api/v3/ui/setup, enroll machine, and declare a session.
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
	var opID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&opID); err != nil {
		t.Fatalf("lookup operator user id: %v", err)
	}

	var machID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ('box-metrics', 'machine', $1, now())
		RETURNING id
	`, opID).Scan(&machID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	rawMachTok := "mach-metrics-secret"
	mHash := sha256.Sum256([]byte(rawMachTok))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, now(), 'bootstrap')
	`, machID, hex.EncodeToString(mHash[:])); err != nil {
		t.Fatalf("seed machine_token: %v", err)
	}
	machHeaders := map[string]string{"X-Agora-Token": rawMachTok}

	resp, decl := doReq(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "dev-bot",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "coder",
		"adapter":     "claude-code",
		"session_key": "conv-key-1",
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session status=%d body=%v", resp.StatusCode, decl)
	}
	sessID := int64(decl["session_id"].(float64))
	sessCode := decl["code"].(string)

	// 1) Push cumulative token snapshots across minutes (including same-minute increment + counter reset).
	pushActivity := func(state string, inTok, outTok, crTok, cwTok int64, reqs int) {
		t.Helper()
		resp, out := doReq(http.MethodPut, "/api/v3/connector/activity", map[string]any{
			"sessions": []map[string]any{
				{
					"session_id": sessID,
					"activity": map[string]any{
						"state": state,
					},
					"tokens": map[string]any{
						"input":       inTok,
						"output":      outTok,
						"cache_read":  crTok,
						"cache_write": cwTok,
						"requests":    reqs,
					},
				},
			},
		}, nil, machHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /connector/activity status=%d body=%v", resp.StatusCode, out)
		}
	}

	// t=15:00:10 -> first send: delta = (1000, 200, 5000, 100, 2)
	pushActivity("working", 1000, 200, 5000, 100, 2)

	// t=15:01:10 -> +60s working, cumulative = (1300, 350, 6200, 100, 5) -> delta = (300, 150, 1200, 0, 3)
	clk.Advance(time.Minute)
	pushActivity("working", 1300, 350, 6200, 100, 5)

	// t=15:01:40 -> same minute, +30s working, cumulative = (1500, 400, 7000, 100, 6) -> delta = (200, 50, 800, 0, 1)
	clk.Advance(30 * time.Second)
	pushActivity("idle", 1500, 400, 7000, 100, 6)

	// t=15:02:10 -> counter reset (backwards to 500): must credit 0 and reset baseline to 500.
	clk.Advance(30 * time.Second)
	pushActivity("idle", 500, 100, 1000, 0, 1)

	// t=15:03:10 -> after reset, +100 input / +40 output from new baseline 500/100.
	clk.Advance(time.Minute)
	pushActivity("idle", 600, 140, 1200, 0, 2)

	// Verify GET /api/v3/ui/usage returns exact summed deltas (1500+100 = 1600 input, 400+40 = 440 output),
	// NOT the wildly inflated sum of cumulative totals!
	resp, usageOut := doReq(http.MethodGet, "/api/v3/ui/usage?window=24h", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/usage status=%d body=%v", resp.StatusCode, usageOut)
	}
	totals, _ := usageOut["totals"].(map[string]any)
	if got := int64(totals["input"].(float64)); got != 1600 {
		t.Fatalf("expected total input tokens 1600 (deltas), got %d (totals=%v)", got, totals)
	}
	if got := int64(totals["output"].(float64)); got != 440 {
		t.Fatalf("expected total output tokens 440 (deltas), got %d", got)
	}
	if got := int64(totals["cache_read"].(float64)); got != 7200 {
		t.Fatalf("expected total cache_read tokens 7200 (deltas), got %d", got)
	}
	if got := int64(totals["requests"].(float64)); got != 7 {
		t.Fatalf("expected total requests 7 (deltas), got %d", got)
	}

	// The last hour (14:04 to 15:04) against the same hour of the six days before it.
	for d := 1; d <= 6; d++ {
		if _, err := pool.Exec(ctx, `
			INSERT INTO activity_minutes (session_id, minute, input_tokens) VALUES ($1, $2, $3)
		`, sessID, time.Date(2026, 12, 2-d, 14, 30, 0, 0, time.UTC), 100*d); err != nil {
			t.Fatalf("seed the hour of day -%d: %v", d, err)
		}
	}
	// Before the hour of the sixth day: that day is whole, and these tokens are not its own.
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_minutes (session_id, minute, input_tokens) VALUES ($1, $2, 7)
	`, sessID, time.Date(2026, 11, 26, 14, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("seed the oldest minute: %v", err)
	}
	resp, usageOut = doReq(http.MethodGet, "/api/v3/ui/usage?window=15m", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/usage status=%d body=%v", resp.StatusCode, usageOut)
	}
	lastHour := usageOut["last_hour"].(map[string]any)
	if got := fmt.Sprint(lastHour["days"]); got != "6" {
		t.Fatalf("expected 6 days measured, got %s", got)
	}
	hourRows := lastHour["rows"].([]any)
	if len(hourRows) != 1 {
		t.Fatalf("expected one row for the last hour, got %v", hourRows)
	}
	hourRow := hourRows[0].(map[string]any)
	if got, want := fmt.Sprint(hourRow["tokens"]), "[9340 100 200 300 400 500 600]"; got != want {
		t.Fatalf("tokens of the last hour = %s, want %s", got, want)
	}
	if hourRow["machine"] != "box-metrics" || hourRow["provider"] != "anthropic" {
		t.Fatalf("unexpected row for the last hour: %v", hourRow)
	}

	// 2) Verify GET /api/v3/activity/history returns non-empty session slices for the Network 3D timeline!
	clk.Advance(time.Minute) // now = 15:04:10 so 15:00..15:03 are all strictly < now
	resp, histOut := doReq(http.MethodGet, "/api/v3/activity/history?since=60&step=5", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /activity/history status=%d body=%v", resp.StatusCode, histOut)
	}
	histSessions, _ := histOut["sessions"].([]any)
	if len(histSessions) != 1 {
		t.Fatalf("expected 1 session in activity/history, got %d (%v)", len(histSessions), histOut)
	}
	hs0 := histSessions[0].(map[string]any)
	if hs0["code"] != sessCode || hs0["machine"] != "box-metrics" {
		t.Fatalf("unexpected activity/history session metadata: %v", hs0)
	}
	slices, _ := hs0["slices"].([]any)
	if len(slices) == 0 {
		t.Fatalf("expected non-empty slices in activity/history, got %v", hs0)
	}
	var sumSliceOut, sumSliceWork int64
	for _, rawSl := range slices {
		sl := rawSl.(map[string]any)
		if _, ok := sl["start"].(string); !ok {
			t.Fatalf("expected slice start string, got %v", sl)
		}
		sumSliceOut += int64(sl["output"].(float64))
		sumSliceWork += int64(sl["working_seconds"].(float64))
	}
	if sumSliceOut != 440 {
		t.Fatalf("expected summed slice output 440, got %d (slices=%v)", sumSliceOut, slices)
	}
	if sumSliceWork != 90 {
		t.Fatalf("expected summed slice working_seconds 90, got %d (slices=%v)", sumSliceWork, slices)
	}

	// Verify machine filter & query validation on /api/v3/activity/history.
	resp, emptyHist := doReq(http.MethodGet, "/api/v3/activity/history?since=60&step=5&machine=other-box", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK || len(emptyHist["sessions"].([]any)) != 0 {
		t.Fatalf("expected empty sessions for unmatched machine filter, got status=%d body=%v", resp.StatusCode, emptyHist)
	}
	resp, _ = doReq(http.MethodGet, "/api/v3/activity/history?since=999999&step=5", nil, opCookie, nil)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for out-of-range since, got %d", resp.StatusCode)
	}

	// Verify GET /api/v3/ui/overview?window_h=24 uses 30-min buckets (48 slices) aligned to grid.
	resp, ovOut := doReq(http.MethodGet, "/api/v3/ui/overview?window_h=24", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/overview?window_h=24 status=%d body=%v", resp.StatusCode, ovOut)
	}
	winObj := ovOut["window"].(map[string]any)
	if int(winObj["bucket_min"].(float64)) != 30 || int(winObj["buckets"].(float64)) != 48 {
		t.Fatalf("expected 24h overview to have bucket_min=30 buckets=48, got %v", winObj)
	}

	// 3) Verify POST /api/v3/ui/telemetry + GET /api/v3/ui/telemetry + path logging!
	resp, postTel := doReq(http.MethodPost, "/api/v3/ui/telemetry", map[string]any{
		"events": []map[string]any{
			{
				"kind":    "appel_lent",
				"view":    "reseau",
				"path":    "/api/v3/ui/overview",
				"dureeMs": 512.5,
				"status":  200,
			},
			{
				"kind":    "longtask",
				"view":    "consommation",
				"dureeMs": 140.0,
			},
		},
	}, opCookie, nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /ui/telemetry status=%d body=%v", resp.StatusCode, postTel)
	}
	if int(postTel["accepted"].(float64)) != 2 {
		t.Fatalf("expected accepted=2, got %v", postTel)
	}

	resp, getTel := doReq(http.MethodGet, "/api/v3/ui/telemetry", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/telemetry status=%d body=%v", resp.StatusCode, getTel)
	}
	front := getTel["front_serveur"].(map[string]any)
	if int(front["total_evenements"].(float64)) != 2 {
		t.Fatalf("expected total_evenements=2, got %v", front)
	}
	back := getTel["back"].(map[string]any)
	routes, _ := back["routes"].([]any)
	if len(routes) == 0 {
		t.Fatalf("expected recorded server route latencies in GET /ui/telemetry, got %v", back)
	}

	// Verify POST /api/v3/ui/telemetry/reset clears counters.
	resp, resetTel := doReq(http.MethodPost, "/api/v3/ui/telemetry/reset", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /ui/telemetry/reset status=%d body=%v", resp.StatusCode, resetTel)
	}
	resetFront := resetTel["front_serveur"].(map[string]any)
	if int(resetFront["total_evenements"].(float64)) != 0 {
		t.Fatalf("expected total_evenements=0 after reset, got %v", resetFront)
	}

	// Verify slog HTTP logs include "path" and "ui telemetry" entries!
	logs := logBuf.String()
	if !strings.Contains(logs, fmt.Sprintf(`"path":"/api/v3/ui/usage"`)) {
		t.Fatalf("expected http request log to include path '/api/v3/ui/usage', logs=%s", logs)
	}
	if !strings.Contains(logs, `"msg":"ui telemetry"`) {
		t.Fatalf("expected 'ui telemetry' log entry, logs=%s", logs)
	}
}
