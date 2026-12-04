package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestDeriveSessionLiveStateUsesBusy(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	inTurn := true
	cases := []struct {
		name string
		pres *ports.SessionPresence
	}{
		{name: "in_turn", pres: &ports.SessionPresence{InTurn: &inTurn}},
		{name: "activity_working", pres: &ports.SessionPresence{ActivityState: "working"}},
		{name: "pulse_alive_busy", pres: &ports.SessionPresence{PulseState: "alive_busy"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := deriveSessionLiveState(now, nil, nil, nil, tc.pres)
			if got != "busy" {
				t.Fatalf("deriveSessionLiveState(%s) = %q, want %q", tc.name, got, "busy")
			}
		})
	}
}

func TestCapabilitiesMarkdownPublicRoute(t *testing.T) {
	router := NewRouter(Dependencies{
		Version: "test-cap",
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v3/capabilities.md", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/capabilities.md status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("Content-Type = %q, want text/markdown", ct)
	}
	body := rec.Body.String()
	for _, needle := range []string{"/api/v3/threads", "/join-requests", "/reject-join", "/mandate", "/served-welcome"} {
		if !strings.Contains(body, needle) {
			t.Fatalf("expected capabilities.md to mention %q", needle)
		}
	}
}

func TestExtractLaunchOfferModelsAndRepos(t *testing.T) {
	caps := map[string]any{
		"models": []any{
			"claude-sonnet-4-6",
			map[string]any{"id": "claude-opus-4-6", "label": "Opus", "default": true},
		},
		"repositories": []any{
			map[string]any{"name": "agora", "path": "/home/dev/agora"},
			map[string]any{"name": "secret-repo", "path": "/home/dev/secret-repo"},
		},
	}
	models := extractLaunchOfferModels(caps)
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d (%v)", len(models), models)
	}
	excluded := map[string]bool{canonicalRepoPathKey("/home/dev/secret-repo"): true}
	repos := extractLaunchOfferRepos(caps, []string{"/home/dev/extra-repo"}, excluded)
	if len(repos) != 2 {
		t.Fatalf("expected 2 non-excluded repos, got %d (%v)", len(repos), repos)
	}
}

func TestCLIAndUIContractParityIntegration(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping integration test: docker daemon unavailable: %v", err)
	}

	const pgPass = "agora_o5_pass"
	pgOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+pgPass,
		"-e", "POSTGRES_DB=agora_o5",
		"postgres:17-alpine",
		"-c", "fsync=off", "-c", "synchronous_commit=off",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(pgOut)))
	}
	pgContainer := strings.TrimSpace(string(pgOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", pgContainer).Run() })

	pgPortOut, err := exec.Command("docker", "port", pgContainer, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port postgres: %v", err)
	}
	_, pgPort, err := net.SplitHostPort(strings.TrimSpace(strings.Split(string(pgPortOut), "\n")[0]))
	if err != nil {
		t.Fatalf("parse postgres port: %v", err)
	}
	dsn := fmt.Sprintf("postgres://agora:%s@127.0.0.1:%s/agora_o5?sslmode=disable", pgPass, pgPort)

	ctx := context.Background()
	var pool *pgxpool.Pool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		p, pErr := postgres.NewPool(ctx, dsn)
		if pErr == nil {
			pool = p
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres container did not become ready in time")
	}
	t.Cleanup(pool.Close)

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate: %v", err)
	}

	clk := &mutableTestClock{now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-o5")
	uiSvc := app.NewUIService(uiRepo, clk, "test-o5")

	router := NewRouter(Dependencies{
		Version:       "test-o5",
		Clock:         clk,
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     ephemeral,
	})
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)

	doJSON := func(method, path string, headers map[string]string, body any) (*http.Response, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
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

	// 0. Public GET /api/v3/capabilities.md requires no auth.
	capResp, err := http.Get(ts.URL + "/api/v3/capabilities.md")
	if err != nil {
		t.Fatalf("GET /api/v3/capabilities.md: %v", err)
	}
	capBytes, _ := io.ReadAll(capResp.Body)
	capResp.Body.Close()
	if capResp.StatusCode != http.StatusOK || !strings.Contains(string(capBytes), "Agora API v3") {
		t.Fatalf("GET /api/v3/capabilities.md status=%d body=%q", capResp.StatusCode, string(capBytes))
	}

	// Setup operator user and enroll a machine.
	setupRes, err := authSvc.Setup(ctx, app.SetupInput{
		Login:            "admin",
		Email:            "admin@example.com",
		DisplayName:      "Admin",
		OrganizationName: "TestOrg",
		PersonalCode:     "secret-code-1234",
	})
	if err != nil {
		t.Fatalf("authSvc.Setup: %v", err)
	}
	uiHeaders := map[string]string{
		"X-Agora-Interface": "1",
		"Cookie":            "agora_interface=" + setupRes.CookieToken,
	}

	enrResp, enrBody := doJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "workstation",
		"account": "admin",
		"kind":    "machine",
	})
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/enroll status=%d body=%v", enrResp.StatusCode, enrBody)
	}
	userCode := enrBody["user_code"].(string)
	deviceCode := enrBody["device_code"].(string)
	appResp, appBody := doJSON(http.MethodPost, "/api/v3/ui/enroll/"+userCode+"/approve", uiHeaders, map[string]any{})
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve enrollment status=%d body=%v", appResp.StatusCode, appBody)
	}
	tokResp, tokBody := doJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": deviceCode,
	})
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("exchange enrollment token status=%d body=%v", tokResp.StatusCode, tokBody)
	}
	machToken := tokBody["token"].(string)
	machHeaders := map[string]string{"X-Agora-Token": machToken}

	// 1. Persist machine declaration + populate UI launch offers.
	declResp, declBody := doJSON(http.MethodPut, "/api/v3/connector/installations", machHeaders, map[string]any{
		"contract":  2,
		"connector": map[string]any{"version": "0.9.0", "fingerprint": "abc123def456"},
		"machine":   map[string]any{"present": map[string]any{"agora/host.session.spawn": map[string]any{"via": "cli"}}, "missing": map[string]any{}},
		"roots":     []string{"/home/dev/projects"},
		"inventory": map[string]any{"tools": []any{map[string]any{"tool": "claude", "installed": true, "version": "1.2.0"}}},
		"system":    map[string]any{"os": "linux", "arch": "amd64"},
		"installations": []any{
			map[string]any{
				"tool":         "claude",
				"version":      "1.2.0",
				"models":       []any{"claude-sonnet-4-6", map[string]any{"id": "claude-opus-4-6", "default": true}},
				"repositories": []any{map[string]any{"name": "agora", "path": "/home/dev/projects/agora"}},
			},
		},
	})
	if declResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v3/connector/installations status=%d body=%v", declResp.StatusCode, declBody)
	}
	var savedCaps, savedSys []byte
	if err := pool.QueryRow(ctx, `SELECT capabilities, system FROM machines WHERE name = 'workstation'`).Scan(&savedCaps, &savedSys); err != nil {
		t.Fatalf("query persisted machine declaration: %v", err)
	}
	if len(savedCaps) == 0 || !strings.Contains(string(savedCaps), "abc123def456") {
		t.Fatalf("expected machines.capabilities to persist connector metadata, got %q", string(savedCaps))
	}
	if len(savedSys) == 0 || !strings.Contains(string(savedSys), "amd64") {
		t.Fatalf("expected machines.system to be persisted, got %q", string(savedSys))
	}

	offersResp, offersBody := doJSON(http.MethodGet, "/api/v3/ui/launch", uiHeaders, nil)
	if offersResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/launch status=%d body=%v", offersResp.StatusCode, offersBody)
	}
	offers, _ := offersBody["offers"].([]any)
	if len(offers) != 1 {
		t.Fatalf("expected 1 launch offer, got %v", offersBody)
	}
	firstOffer := offers[0].(map[string]any)
	if models, _ := firstOffer["models"].([]any); len(models) != 2 {
		t.Fatalf("expected 2 models in launch offer, got %v", firstOffer["models"])
	}
	if repos, _ := firstOffer["repositories"].([]any); len(repos) != 1 {
		t.Fatalf("expected 1 repository in launch offer, got %v", firstOffer["repositories"])
	}

	// Declare three sessions: alpha, beta, and gamma.
	s1Resp, s1Body := doJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name":       "alpha",
		"agent_type": "claude",
		"role":       "lead-alpha",
	})
	if s1Resp.StatusCode != http.StatusOK && s1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare alpha status=%d body=%v", s1Resp.StatusCode, s1Body)
	}
	s1ID := int64(s1Body["session_id"].(float64))
	s1Code := s1Body["code"].(string)
	s1Headers := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": fmt.Sprintf("%d", s1ID),
	}

	s2Resp, s2Body := doJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name":       "beta",
		"agent_type": "claude",
		"role":       "worker-beta",
	})
	if s2Resp.StatusCode != http.StatusOK && s2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare beta status=%d body=%v", s2Resp.StatusCode, s2Body)
	}
	s2ID := int64(s2Body["session_id"].(float64))
	s2Code := s2Body["code"].(string)
	s2Headers := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": fmt.Sprintf("%d", s2ID),
	}

	s3Resp, s3Body := doJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name":       "gamma",
		"agent_type": "claude",
		"role":       "peer-gamma",
	})
	if s3Resp.StatusCode != http.StatusOK && s3Resp.StatusCode != http.StatusCreated {
		t.Fatalf("declare gamma status=%d body=%v", s3Resp.StatusCode, s3Body)
	}

	// 2. Create two threads: T1 (alpha + gamma, invitation) and T2 (alpha + beta).
	t1Resp, t1Body := doJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
		"subject":      "Alpha private thread",
		"access":       "invitation",
		"participants": []string{"gamma@workstation"},
	})
	if t1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("create T1 status=%d body=%v", t1Resp.StatusCode, t1Body)
	}
	t1ID := int64(t1Body["id"].(float64))

	t2Resp, t2Body := doJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
		"subject":      "Shared alpha beta thread",
		"participants": []string{"beta@workstation"},
	})
	if t2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("create T2 status=%d body=%v", t2Resp.StatusCode, t2Body)
	}
	t2ID := int64(t2Body["id"].(float64))

	// 3. GET /api/v3/threads for beta returns only T2 by default, and both T1+T2 with ?view=owner.
	listDefResp, listDefBody := doJSON(http.MethodGet, "/api/v3/threads", s2Headers, nil)
	if listDefResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/threads (default) status=%d body=%v", listDefResp.StatusCode, listDefBody)
	}
	defItems := listDefBody["items"].([]any)
	if len(defItems) != 1 || int64(defItems[0].(map[string]any)["id"].(float64)) != t2ID {
		t.Fatalf("expected beta default thread list to contain only T2 (%d), got %v", t2ID, defItems)
	}

	listOwnResp, listOwnBody := doJSON(http.MethodGet, "/api/v3/threads?view=owner", s2Headers, nil)
	if listOwnResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/threads?view=owner status=%d body=%v", listOwnResp.StatusCode, listOwnBody)
	}
	ownItems := listOwnBody["items"].([]any)
	if len(ownItems) != 2 {
		t.Fatalf("expected beta ?view=owner to return 2 threads, got %d (%v)", len(ownItems), ownItems)
	}

	// 4. Decisions persisted & read back in thread detail and /decisions.
	decResp, decBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", t2ID), s1Headers, map[string]any{
		"text": "Ship Go server cutover on Friday",
	})
	if decResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST decision status=%d body=%v", decResp.StatusCode, decBody)
	}
	thDetailResp, thDetailBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", t2ID), s1Headers, nil)
	if thDetailResp.StatusCode != http.StatusOK {
		t.Fatalf("GET thread detail status=%d body=%v", thDetailResp.StatusCode, thDetailBody)
	}
	if int(thDetailBody["decisions_total"].(float64)) != 1 {
		t.Fatalf("expected decisions_total=1 in thread detail, got %v", thDetailBody["decisions_total"])
	}
	decs := thDetailBody["decisions"].([]any)
	if len(decs) != 1 || decs[0].(map[string]any)["text"] != "Ship Go server cutover on Friday" {
		t.Fatalf("unexpected decisions in thread detail: %v", decs)
	}
	decListResp, decListBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decisions", t2ID), s1Headers, nil)
	if decListResp.StatusCode != http.StatusOK || int(decListBody["total"].(float64)) != 1 {
		t.Fatalf("GET /decisions status=%d body=%v", decListResp.StatusCode, decListBody)
	}

	// 5. `read --new` (GET /messages?limit=20 without cursors) resumes from received_upto.
	m1Resp, m1Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", t2ID), s1Headers, map[string]any{
		"content": "First message before beta reads",
	})
	if m1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("post m1 status=%d body=%v", m1Resp.StatusCode, m1Body)
	}
	// Beta reads all messages (establishes received_upto = m1).
	r1Resp, r1Body := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?limit=20", t2ID), s2Headers, nil)
	if r1Resp.StatusCode != http.StatusOK {
		t.Fatalf("beta initial read status=%d body=%v", r1Resp.StatusCode, r1Body)
	}
	if len(r1Body["items"].([]any)) != 2 {
		t.Fatalf("expected 2 messages (opened + m1) on initial read, got %v", r1Body["items"])
	}
	// Alpha posts m2.
	m2Resp, m2Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", t2ID), s1Headers, map[string]any{
		"content": "Second message after beta read",
	})
	if m2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("post m2 status=%d body=%v", m2Resp.StatusCode, m2Body)
	}
	m2ID := int64(m2Body["message"].(map[string]any)["id"].(float64))

	// Beta calls `read --new` (only ?limit=20, no after/before) -> should return ONLY m2!
	r2Resp, r2Body := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?limit=20", t2ID), s2Headers, nil)
	if r2Resp.StatusCode != http.StatusOK {
		t.Fatalf("beta read --new status=%d body=%v", r2Resp.StatusCode, r2Body)
	}
	r2Items := r2Body["items"].([]any)
	if len(r2Items) != 1 || int64(r2Items[0].(map[string]any)["id"].(float64)) != m2ID {
		t.Fatalf("expected read --new to return only m2 (%d), got %v", m2ID, r2Items)
	}
	// Calling `read --new` again with no new messages returns 0 items.
	r3Resp, r3Body := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?limit=20", t2ID), s2Headers, nil)
	if r3Resp.StatusCode != http.StatusOK || len(r3Body["items"].([]any)) != 0 {
		t.Fatalf("expected 0 items on second read --new, got status=%d body=%v", r3Resp.StatusCode, r3Body)
	}
	// Explicit ?after=0 forces reading from the beginning (returns opened + m1 + m2).
	rAllResp, rAllBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0&limit=20", t2ID), s2Headers, nil)
	if rAllResp.StatusCode != http.StatusOK || len(rAllBody["items"].([]any)) != 3 {
		t.Fatalf("expected 3 items with ?after=0, got status=%d body=%v", rAllResp.StatusCode, rAllBody)
	}

	// 6. UI thread launch forwards reasoning & isolation into action parameters.
	uiLaunchResp, uiLaunchBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/launch", t2ID), uiHeaders, map[string]any{
		"machine":    "workstation",
		"tool":       "claude",
		"repository": "agora",
		"role":       "reviewer",
		"brief":      "Review the changes",
		"model":      "claude-opus-4-6",
		"reasoning":  "high",
		"isolation":  "worktree",
	})
	if uiLaunchResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/ui/threads/{id}/launch status=%d body=%v", uiLaunchResp.StatusCode, uiLaunchBody)
	}
	launchActID := int64(uiLaunchBody["action_id"].(float64))
	var rawParams []byte
	if err := pool.QueryRow(ctx, `SELECT parameters FROM actions WHERE id = $1`, launchActID).Scan(&rawParams); err != nil {
		t.Fatalf("query launch action parameters: %v", err)
	}
	var launchParams map[string]any
	_ = json.Unmarshal(rawParams, &launchParams)
	if launchParams["reasoning"] != "high" || launchParams["isolation"] != "worktree" {
		t.Fatalf("expected reasoning=high and isolation=worktree in launch params, got %v", launchParams)
	}

	// 7. Missing CLI routes: join-requests, reject-join, mandate, served-welcome.
	jrResp, jrBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/join-requests", t1ID), s2Headers, map[string]any{
		"reason": "I can help with the backend tests",
	})
	if jrResp.StatusCode != http.StatusCreated || jrBody["free"] != false || jrBody["channel"] != "breadcrumb" {
		t.Fatalf("POST /join-requests status=%d body=%v", jrResp.StatusCode, jrBody)
	}

	rejResp, rejBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/reject-join", t1ID), s1Headers, map[string]any{
		"target": s2Code,
		"reason": "Scope is frozen",
	})
	if rejResp.StatusCode != http.StatusOK || rejBody["ok"] != true {
		t.Fatalf("POST /reject-join status=%d body=%v", rejResp.StatusCode, rejBody)
	}

	mandResp, mandBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", t2ID), s2Headers, map[string]any{
		"human_spoke_at": clk.Now().UTC().Format(time.RFC3339),
		"line":           "User asked beta to lead the rollout",
	})
	if mandResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /mandate status=%d body=%v", mandResp.StatusCode, mandBody)
	}
	mandObj, _ := mandBody["mandate"].(map[string]any)
	if mandObj == nil || mandObj["holder"] == nil {
		t.Fatalf("expected mandate.holder to be populated, got %v", mandBody["mandate"])
	}

	// Push served welcome via connector, then read back via GET /api/v3/sessions/{id}/served-welcome.
	putWelResp, putWelBody := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/connector/sessions/%d/welcome", s1ID), machHeaders, map[string]any{
		"tool":           "claude",
		"source":         "hook",
		"body":           "Welcome alpha! Exact served sheet.",
		"characters":     34,
		"bytes":          34,
		"max_characters": 4000,
		"max_bytes":      4000,
		"short":          false,
	})
	if putWelResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT served welcome status=%d body=%v", putWelResp.StatusCode, putWelBody)
	}
	getWelResp, getWelBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/served-welcome", s1ID), s1Headers, nil)
	if getWelResp.StatusCode != http.StatusOK || getWelBody["body"] != "Welcome alpha! Exact served sheet." {
		t.Fatalf("GET /served-welcome status=%d body=%v", getWelResp.StatusCode, getWelBody)
	}

	// 8. Terminate by session code and handoff by session role (no 400).
	hoResp, hoBody := doJSON(http.MethodPost, "/api/v3/sessions/worker-beta/handoffs", uiHeaders, map[string]any{
		"reason": "context full",
	})
	if hoResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /sessions/worker-beta/handoffs status=%d body=%v", hoResp.StatusCode, hoBody)
	}

	termResp, termBody := doJSON(http.MethodPost, "/api/v3/sessions/"+s1Code+"/terminate", uiHeaders, map[string]any{
		"reason": "done with task",
	})
	if termResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /sessions/%s/terminate status=%d body=%v", s1Code, termResp.StatusCode, termBody)
	}
}
