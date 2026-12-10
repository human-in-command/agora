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
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestReceiptsAndTabsParityIntegration(t *testing.T) {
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

	// 1. Setup admin user via /api/v3/ui/setup and extract interface cookie.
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
	var adminUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&adminUserID); err != nil {
		t.Fatalf("lookup operator user id: %v", err)
	}

	// 2. Enroll a machine and declare a live agent session.
	var machID int64
	machToken := "test-machine-token-receipts-tabs"
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, capabilities, created_at)
		VALUES ('workstation', 'machine', $1, $2::jsonb, now())
		RETURNING id
	`, adminUserID, `{
		"contrat": 1,
		"declare_le": "2026-12-02T12:00:00Z",
		"connecteur": {"version": "0.10.0", "empreinte": "abc123"},
		"presentes": {"agora/host.fs.browse": {"via": "connector"}},
		"inventaire": {
			"outils": [{"outil": "claude-code", "etat": "detecte", "installe": true, "version": "2.1.0"}],
			"racines": [{"chemin": "/srv/work", "etat": "detecte"}],
			"comptes": [{"fournisseur": "anthropic", "libelle": "Max", "etat": "detecte", "identifiant_stable": true}]
		}
	}`).Scan(&machID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	machHash := sha256.Sum256([]byte(machToken))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, now(), 'bootstrap')
	`, machID, hex.EncodeToString(machHash[:])); err != nil {
		t.Fatalf("insert machine token: %v", err)
	}
	machHeaders := map[string]string{"X-Agora-Token": machToken}

	// Declare agent session.
	resp, decl := doReq(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":       "worker",
		"agent_type": "claude-code",
		"repo":       "demo-repo",
		"role":       "Builder",
		"wake_mode":  "push",
	}, nil, machHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("declare session status=%d body=%v", resp.StatusCode, decl)
	}
	sessID := int64(decl["session_id"].(float64))
	sessCode := decl["code"].(string)
	sessHeaders := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": sessCode,
	}

	// Set model and reasoning on the session, plus working presence.
	if _, err := pool.Exec(ctx, `
		UPDATE sessions SET model = 'claude-opus-5-5', reasoning = 'max' WHERE id = $1
	`, sessID); err != nil {
		t.Fatalf("update session model/reasoning: %v", err)
	}
	if err := eph.UpsertPresence(ctx, ports.SessionPresence{
		SessionID:     sessID,
		ActivityState: "working",
		LastSeenAt:    time.Now().UTC(),
	}, 5*time.Minute); err != nil {
		t.Fatalf("upsert presence: %v", err)
	}

	// 3. Test Bug 1: Read receipts (remis -> lu) + SSE notification.
	resp, thOut := doReq(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Receipts check",
		"participants": []string{"worker@workstation"},
	}, opCookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create thread status=%d body=%v", resp.StatusCode, thOut)
	}
	threadID := int64(thOut["id"].(float64))

	resp, postOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Hello worker, please read this.",
	}, opCookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post message status=%d body=%v", resp.StatusCode, postOut)
	}
	var msgID int64
	if v, ok := postOut["id"].(float64); ok {
		msgID = int64(v)
	} else if v, ok := postOut["message_id"].(float64); ok {
		msgID = int64(v)
	} else if m, ok := postOut["message"].(map[string]any); ok {
		msgID = int64(m["id"].(float64))
	} else {
		t.Fatalf("unexpected post message response: %v", postOut)
	}
	msgIDKey := fmt.Sprintf("%d", msgID)

	// Before agent reads: open recipient session has inbox_msg_cursor < msgID -> remis=true, lu=false.
	resp, listBefore := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list messages before read status=%d body=%v", resp.StatusCode, listBefore)
	}
	dlvBefore, _ := listBefore["delivery"].(map[string]any)
	entryBefore, _ := dlvBefore[msgIDKey].(map[string]any)
	if entryBefore == nil || entryBefore["remis"] != true || entryBefore["lu"] != false {
		t.Fatalf("expected remis=true lu=false before read, got %v", entryBefore)
	}
	if entryBefore["busy"] != true {
		t.Fatalf("expected busy=true while the recipient is working, got %v", entryBefore)
	}

	// Agent reads the thread -> updates thread_receipts (mode=poll) and publishes receipt.updated SSE.
	resp, agentRead := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, nil, sessHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("agent read status=%d body=%v", resp.StatusCode, agentRead)
	}

	// Operator re-reads thread -> delivery flips to remis=true, lu=true!
	resp, listAfter := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list messages after read status=%d body=%v", resp.StatusCode, listAfter)
	}
	dlvAfter, _ := listAfter["delivery"].(map[string]any)
	entryAfter, _ := dlvAfter[msgIDKey].(map[string]any)
	if entryAfter == nil || entryAfter["remis"] != true || entryAfter["lu"] != true {
		t.Fatalf("expected remis=true lu=true after agent read, got %v", entryAfter)
	}
	if entryAfter["busy"] != false {
		t.Fatalf("expected busy=false once read, got %v", entryAfter)
	}

	// Bonus: reactions on message must appear both on item["reactions"] AND in top-level reactions
	// even on an empty incremental poll (?after=<msgID>).
	resp, rxOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions", threadID, msgID), map[string]any{
		"emoji": "👍",
	}, opCookie, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("add reaction status=%d body=%v", resp.StatusCode, rxOut)
	}
	resp, listWithRx := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list messages with reaction status=%d body=%v", resp.StatusCode, listWithRx)
	}
	foundItemRx := false
	for _, rawItem := range listWithRx["items"].([]any) {
		it := rawItem.(map[string]any)
		if int64(it["id"].(float64)) == msgID {
			rxs, ok := it["reactions"].([]any)
			if !ok || len(rxs) != 1 {
				t.Fatalf("expected 1 reaction on item[%d], got %v", msgID, it["reactions"])
			}
			foundItemRx = true
		}
	}
	if !foundItemRx {
		t.Fatalf("message %d not found in items", msgID)
	}
	resp, pollEmpty := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=%d", threadID, msgID), nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("incremental poll status=%d body=%v", resp.StatusCode, pollEmpty)
	}
	pollRx, _ := pollEmpty["reactions"].(map[string]any)
	if pollRx == nil || len(pollRx[msgIDKey].([]any)) != 1 {
		t.Fatalf("expected full-thread reactions preserved on empty incremental poll, got %v", pollEmpty["reactions"])
	}

	// 4. Test Bug 2 (Usage / Consos): real tokens, model, repo_colors, launcher, thread_id.
	if _, err := pool.Exec(ctx, `
		INSERT INTO activity_minutes (session_id, minute, working_seconds, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests)
		VALUES ($1, date_trunc('minute', now()), 45, 12000, 3000, 500000, 15000, 7)
	`, sessID); err != nil {
		t.Fatalf("insert activity_minutes: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repo_colors (owner_user_id, repo, slot) VALUES ($1, 'demo-repo', 4)
	`, adminUserID); err != nil {
		t.Fatalf("insert repo_colors: %v", err)
	}
	resp, usageOut := doReq(http.MethodGet, "/api/v3/ui/usage?window=24h", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get ui/usage status=%d body=%v", resp.StatusCode, usageOut)
	}
	totals := usageOut["totals"].(map[string]any)
	if int64(totals["tokens"].(float64)) != 530000 {
		t.Fatalf("totals.tokens = %v, want 530000", totals["tokens"])
	}
	if int64(totals["cache_read"].(float64)) != 500000 || int64(totals["requests"].(float64)) != 7 {
		t.Fatalf("unexpected totals breakdown: %v", totals)
	}
	uSessions := usageOut["sessions"].([]any)
	if len(uSessions) != 1 {
		t.Fatalf("expected 1 usage session, got %d", len(uSessions))
	}
	us0 := uSessions[0].(map[string]any)
	if us0["model"] != "claude-opus-5-5" || int64(us0["tokens"].(float64)) != 530000 {
		t.Fatalf("unexpected usage session row: %v", us0)
	}
	uRepos := usageOut["repositories"].([]any)
	if len(uRepos) != 1 || int(uRepos[0].(map[string]any)["color"].(float64)) != 4 {
		t.Fatalf("unexpected usage repositories: %v", uRepos)
	}

	// 5. Test Bug 3 (Sessions tab): busy state, structured effort, batched threads.
	resp, sessOut := doReq(http.MethodGet, "/api/v3/ui/sessions", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get ui/sessions status=%d body=%v", resp.StatusCode, sessOut)
	}
	sItems := sessOut["sessions"].([]any)
	if len(sItems) != 1 {
		t.Fatalf("expected 1 session in ui/sessions, got %d", len(sItems))
	}
	s0 := sItems[0].(map[string]any)
	if s0["state"] != "busy" {
		t.Fatalf("expected state='busy', got %v", s0["state"])
	}
	eff, _ := s0["effort"].(map[string]any)
	if eff == nil || eff["level"] != "max" || eff["source"] != "requested" {
		t.Fatalf("expected structured effort {level:max, source:requested}, got %v", s0["effort"])
	}
	thMap := s0["threads"].(map[string]any)
	openThs := thMap["open"].([]any)
	if len(openThs) != 1 {
		t.Fatalf("expected 1 open thread on session, got %v", openThs)
	}

	// 6. Test Bug 4 & 5 (Machines & Subscriptions): confirmed repos + full tool_accounts with quotas.
	var taID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities, created_at)
		VALUES ($1, 'anthropic', 'Max Plan', 'subscription', 'anthropic:org1:acc1', $2::jsonb, now())
		RETURNING id
	`, adminUserID, `{
		"plan": "Max",
		"provider_libelle": "Anthropic",
		"principale": "workstation",
		"presentes": {"agora/account.quota.read": {"via": "oauth", "fiabilite": "observe"}},
		"postes": {"workstation": {"cle": "anthropic:org1:acc1", "etat": "confirme", "outils": ["claude-code"]}}
	}`).Scan(&taID); err != nil {
		t.Fatalf("insert tool_account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, measured_at, source, reliability, machine)
		VALUES ($1, '', 'semaine', 42.5, now(), 'oauth', 'observed', 'workstation')
	`, taID); err != nil {
		t.Fatalf("insert quota: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, capabilities, measured_at)
		VALUES ($1, 'claude-code', '2.1.0', $2, $3::jsonb, now())
	`, machID, taID, `{
		"presentes": {"agora/host.session.spawn": {"via": "cli"}, "agora/session.terminate": {"via": "cli"}},
		"depots_detail": [{"chemin": "/srv/work/demo-repo", "nom": "demo-repo", "source": "root"}]
	}`); err != nil {
		t.Fatalf("insert installation: %v", err)
	}
	for _, ch := range []struct {
		kind string
		key  string
	}{
		{"tool", "claude-code"},
		{"root", "/srv/work"},
		{"repository", "/srv/work/demo-repo"},
		{"tool_account", "anthropic:org1:acc1"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
			VALUES ($1, $2, $3, 'confirmed', now(), 'operator')
		`, machID, ch.kind, ch.key); err != nil {
			t.Fatalf("insert inventory_choice %s: %v", ch.kind, err)
		}
	}

	resp, machOut := doReq(http.MethodGet, "/api/v3/machines", nil, opCookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get /api/v3/machines status=%d body=%v", resp.StatusCode, machOut)
	}
	taList := machOut["tool_accounts"].([]any)
	if len(taList) != 1 {
		t.Fatalf("expected 1 tool_account, got %d", len(taList))
	}
	ta0 := taList[0].(map[string]any)
	if ta0["provider_label"] != "Anthropic" || ta0["plan"] != "Max" || ta0["stable_identifier"] != true {
		t.Fatalf("unexpected tool_account fields: %v", ta0)
	}
	taQuotas, ok := ta0["quotas"].([]any)
	if !ok || len(taQuotas) != 1 {
		t.Fatalf("expected 1 quota on tool_account, got %v", ta0["quotas"])
	}
	q0 := taQuotas[0].(map[string]any)
	if q0["window"] != "week" || q0["unit"] != "percent" || q0["official"] != false {
		t.Fatalf("unexpected quota shape: %v", q0)
	}
	taMachines, ok := ta0["machines"].([]any)
	if !ok || len(taMachines) != 1 || taMachines[0].(map[string]any)["state"] != "confirmed" {
		t.Fatalf("unexpected tool_account machines: %v", ta0["machines"])
	}

	mList := machOut["machines"].([]any)
	if len(mList) != 1 {
		t.Fatalf("expected 1 machine, got %d", len(mList))
	}
	m0 := mList[0].(map[string]any)
	if int(m0["to_confirm"].(float64)) != 0 || int(m0["repositories_to_check"].(float64)) != 0 {
		t.Fatalf("expected to_confirm=0 and repositories_to_check=0, got to_confirm=%v repos_to_check=%v",
			m0["to_confirm"], m0["repositories_to_check"])
	}
	mRepos := m0["repositories"].([]any)
	if len(mRepos) != 1 {
		t.Fatalf("expected 1 repository on machine, got %v", mRepos)
	}
	r0 := mRepos[0].(map[string]any)
	if r0["state"] != "confirmed" || r0["checked"] != true || r0["declared"] != true {
		t.Fatalf("expected confirmed+checked+declared repository, got %v", r0)
	}
	mTAIDs := m0["tool_accounts"].([]any)
	if len(mTAIDs) != 1 || int64(mTAIDs[0].(float64)) != taID {
		t.Fatalf("expected machine.tool_accounts=[%d], got %v", taID, mTAIDs)
	}
	// Verify unused import guard.
	_ = domain.ActorOperator
}
