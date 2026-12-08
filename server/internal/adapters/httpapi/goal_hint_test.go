package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/testpg"
)

func TestDetectVolatileGoalHint(t *testing.T) {
	volatileCases := []struct {
		name string
		goal string
	}{
		{"multiple ticket IDs comma", "ABC-12, ABC-13, ABC-14, ABC-15 — next batch"},
		{"multiple ticket IDs slash", "PROJ-101 / PROJ-102 / PROJ-103 / PROJ-104"},
		{"commit SHA sequence", "Merged a1b2c3d and 9f8e7d6 into main"},
		{"single commit SHA with context", "Deploy commit 4c8f1a2 to staging"},
		{"status log EN in progress", "In progress: auth refactor"},
		{"status log EN done and next", "Done: login; next: billing"},
		{"status log EN wip", "WIP: migrating sessions table"},
		{"status log EN currently working", "Currently working on cache invalidation"},
		{"status log EN status eta", "Status: green, ETA: Friday"},
		{"status log FR en cours", "En cours : refonte du connecteur"},
		{"status log FR a venir", "Fait : lot 1, à venir : lot 2"},
		{"status log FR termine", "Terminé : schéma SQL ; suivantes : tests"},
		{"multiple ISO dates", "2026-12-01 design, 2026-12-08 review, 2026-12-15 release"},
		{"multiple numeric dates", "01/12 proto, 08/12 review, 15/12 prod"},
		{"status checklist emojis", "✅ Auth shipped, ⏳ Billing next"},
	}

	for _, tc := range volatileCases {
		t.Run("volatile/"+tc.name, func(t *testing.T) {
			hint := DetectVolatileGoalHint(tc.goal)
			if hint == "" {
				t.Errorf("DetectVolatileGoalHint(%q) = empty, want non-empty hint", tc.goal)
			}
			if !strings.Contains(strings.ToLower(hint), "compass") {
				t.Errorf("hint should explain stable compass concept, got %q", hint)
			}
		})
	}

	cleanCases := []struct {
		name string
		goal string
	}{
		{"empty", ""},
		{"simple deliverable", "Implement login flow"},
		{"simple bug fix", "Fix OAuth timeout"},
		{"single ticket ref", "Fix PROJ-42 OAuth timeout"},
		{"targeted 2-ticket batch", "Deliver PROJ-101 and PROJ-102"},
		{"targeted 3-ticket batch", "Deliver PROJ-101, PROJ-102 and PROJ-103"},
		{"dated event with 2 dates", "Demo 09/12 with check on 08/12"},
		{"ongoing durable scope", "Ongoing architecture and maintenance of the billing API"},
		{"domain word upcoming", "Fix upcoming event reminder bug"},
		{"quarterly deliverable", "Deliver user onboarding flow for Q2"},
		{"collaborative scope", "Co-design the plugin API and review protocol proposals"},
		{"reliability scope", "Keep the database schema and migration tooling reliable"},
		{"single hex-like word", "Refactor the facade layer for cleaner adapters"},
	}

	for _, tc := range cleanCases {
		t.Run("clean/"+tc.name, func(t *testing.T) {
			if hint := DetectVolatileGoalHint(tc.goal); hint != "" {
				t.Errorf("DetectVolatileGoalHint(%q) = %q, want empty (no false positive)", tc.goal, hint)
			}
		})
	}
}

func TestCapabilitiesMarkdownDocumentsGoalCompass(t *testing.T) {
	router := NewRouter(Dependencies{})
	req := httptest.NewRequest(http.MethodGet, "/api/v3/capabilities.md", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/capabilities.md status=%d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"stable compass", "targeted thread", "ongoing thread"} {
		if !strings.Contains(strings.ToLower(body), want) {
			t.Errorf("capabilities.md missing %q", want)
		}
	}
}

func TestGoalEndpointsReturnNonBlockingHint(t *testing.T) {
	pool := testpg.NewDatabase(t)

	clk := &mutableTestClock{now: time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessionSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-goal-hint")
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-goal-hint")

	router := NewRouter(Dependencies{
		Version:    "test-goal-hint",
		Logger:     logger,
		DB:         pool,
		Auth:       authSvc,
		Enrollment: enrSvc,
		Machines:   machSvc,
		Sessions:   sessionSvc,
		Messaging:  msgSvc,
		UI:         uiSvc,
		Clock:      clk,
		EventBus:   bus,
		Ephemeral:  ephemeral,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	doJSON := func(method, path string, payload any, headers map[string]string, cookies []*http.Cookie) (*http.Response, map[string]any) {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	setupResp, _ := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "secret-pass-1234",
	}, map[string]string{"X-Agora-Interface": "1"}, nil)
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d", setupResp.StatusCode)
	}
	opCookies := setupResp.Cookies()
	opHeaders := map[string]string{"X-Agora-Interface": "1"}

	instResp, instBody := doJSON(http.MethodPost, "/api/v3/ui/installations", map[string]any{}, opHeaders, opCookies)
	if instResp.StatusCode != http.StatusCreated {
		t.Fatalf("create installation code status=%d body=%v", instResp.StatusCode, instBody)
	}
	exchResp, exchBody := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    instBody["code"],
		"machine": "box-goalhint",
	}, nil, nil)
	if exchResp.StatusCode != http.StatusOK {
		t.Fatalf("exchange code status=%d body=%v", exchResp.StatusCode, exchBody)
	}
	machToken, _ := exchBody["token"].(string)
	sessResp, sessBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "coder",
		"adapter":     "claude-code",
		"session_key": "conv-goalhint-1",
	}, map[string]string{"X-Agora-Token": machToken}, nil)
	if sessResp.StatusCode != http.StatusOK && sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session status=%d body=%v", sessResp.StatusCode, sessBody)
	}
	sessCode, _ := sessBody["code"].(string)
	sessHeaders := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": sessCode,
	}

	peerResp, peerBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "peer",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "reviewer",
		"adapter":     "claude-code",
		"session_key": "conv-goalhint-2",
	}, map[string]string{"X-Agora-Token": machToken}, nil)
	if peerResp.StatusCode != http.StatusOK && peerResp.StatusCode != http.StatusCreated {
		t.Fatalf("declare peer session status=%d body=%v", peerResp.StatusCode, peerBody)
	}

	// 1. POST /api/v3/threads with volatile goal -> 201 Created + non-blocking hint.
	resp, body := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Volatile create test",
		"goal":         "In progress: ABC-12, ABC-13",
		"participants": []string{"peer@box-goalhint"},
	}, sessHeaders, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/threads status=%d want 201 body=%v", resp.StatusCode, body)
	}
	hint, _ := body["hint"].(string)
	if hint == "" {
		t.Fatalf("expected non-empty hint on volatile POST /api/v3/threads, got %v", body)
	}
	threadID := int64(body["id"].(float64))

	// 2. POST /api/v3/threads/{id}/goal with volatile goal -> 200 OK + non-blocking hint.
	resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": "Done: login; next: billing",
	}, sessHeaders, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /threads/{id}/goal status=%d want 200 body=%v", resp.StatusCode, body)
	}
	if body["goal"] != "Done: login; next: billing" {
		t.Fatalf("goal not persisted: %v", body["goal"])
	}
	if h, _ := body["hint"].(string); h == "" {
		t.Fatalf("expected non-empty hint on volatile POST /threads/{id}/goal, got %v", body)
	}

	// 3. PATCH /api/v3/threads/{id}/goal with clean goal -> 200 OK, no hint.
	resp, body = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": "Implement OAuth login flow",
	}, sessHeaders, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /threads/{id}/goal status=%d want 200 body=%v", resp.StatusCode, body)
	}
	if _, hasHint := body["hint"]; hasHint {
		t.Fatalf("expected no hint on clean goal, got %v", body["hint"])
	}

	// 4. PUT /api/v3/threads/{id}/goal with volatile goal -> 200 OK + non-blocking hint.
	resp, body = doJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": "En cours : migration SQL",
	}, sessHeaders, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /threads/{id}/goal status=%d want 200 body=%v", resp.StatusCode, body)
	}
	if h, _ := body["hint"].(string); h == "" {
		t.Fatalf("expected non-empty hint on volatile PUT /threads/{id}/goal, got %v", body)
	}
}
