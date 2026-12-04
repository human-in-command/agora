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
	"strings"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type secretTestEvent struct {
	Channel string
	Event   ports.Event
}

type secretSpyEventBus struct {
	mu     sync.Mutex
	events []secretTestEvent
}

func (b *secretSpyEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, secretTestEvent{Channel: channel, Event: ev})
	return nil
}

type noopSubscription struct {
	ch chan ports.Event
}

func (s *noopSubscription) Events() <-chan ports.Event { return s.ch }
func (s *noopSubscription) Close() error               { close(s.ch); return nil }

func (b *secretSpyEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return &noopSubscription{ch: make(chan ports.Event)}, nil
}

func (b *secretSpyEventBus) has(channel, eventType string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.events {
		if e.Channel == channel && e.Event.Type == eventType {
			return true
		}
	}
	return false
}

func (b *secretSpyEventBus) containsPlaintext(secret string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.events {
		if strings.Contains(string(e.Event.Payload), secret) {
			return true
		}
	}
	return false
}

func TestAgentToHumanSecretsIntegration(t *testing.T) {
	pool, _ := startConnectorTestPG(t)
	spyBus := &secretSpyEventBus{}

	clk := ports.NewFakeClock(time.Now().UTC().Truncate(time.Second))
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	secretRing, err := domain.NewSecretKeyRing("human-test-v1", bytes.Repeat([]byte{0x37}, domain.SecretKeySizeBytes))
	if err != nil {
		t.Fatalf("NewSecretKeyRing: %v", err)
	}

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-secrets")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, spyBus, clk)
	contentSvc := app.NewContentService(tx, contentRepo, nil, clk, secretRing)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-secrets",
		DB:         pool,
		Clock:      clk,
		Logger:     logger,
		Auth:       authSvc,
		Enrollment: enrSvc,
		Machines:   machSvc,
		Sessions:   sessSvc,
		Messaging:  msgSvc,
		Content:    contentSvc,
		EventBus:   spyBus,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	httpClient := &http.Client{Timeout: 15 * time.Second}
	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(rawResp, &out)
		return resp, out, rawResp
	}

	// 1. Setup operator account.
	setupResp, setupJSON, rawSetup := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Test Org",
		"personal_code":     "super-secret-code-1234",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d, body = %s", setupResp.StatusCode, string(rawSetup))
	}
	var opCookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			opCookie = c.Name + "=" + c.Value
			break
		}
	}
	if opCookie == "" {
		t.Fatalf("missing interface cookie from setup (%v)", setupJSON)
	}
	opHeaders := map[string]string{
		"Cookie":            opCookie,
		"X-Agora-Interface": "1",
	}

	var ownerUserID int64
	if err := pool.QueryRow(context.Background(), `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("query owner user id: %v", err)
	}

	// 2. Enroll workstation machine and register two agent sessions: participant + outsider.
	enrResp, enrJSON, rawEnr := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation",
		"account": "owner",
		"kind":    "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status = %d, body = %s", enrResp.StatusCode, string(rawEnr))
	}
	userCode := enrJSON["user_code"].(string)
	deviceCode := enrJSON["device_code"].(string)

	accResp, _, rawAcc := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", nil, opHeaders)
	if accResp.StatusCode != http.StatusOK {
		t.Fatalf("approve enrollment status = %d, body = %s", accResp.StatusCode, string(rawAcc))
	}
	pollResp, pollJSON, rawPoll := doJSON(http.MethodPost, "/api/v3/enroll/token", map[string]any{
		"device_code": deviceCode,
	}, nil)
	if pollResp.StatusCode != http.StatusOK {
		t.Fatalf("poll enrollment token status = %d, body = %s", pollResp.StatusCode, string(rawPoll))
	}
	machToken := pollJSON["token"].(string)
	machHeaders := map[string]string{"X-Agora-Token": machToken}

	openSess := func(name, role string) map[string]string {
		resp, out, raw := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
			"name":       name,
			"agent_type": "claude-code",
			"repo":       "demo",
			"role":       role,
		}, machHeaders)
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			t.Fatalf("open session %s status = %d, body = %s", name, resp.StatusCode, string(raw))
		}
		code := out["code"].(string)
		return map[string]string{
			"X-Agora-Token":   machToken,
			"X-Agora-Session": code,
		}
	}
	agentHeaders := openSess("backend-agent", "backend")
	outsiderHeaders := openSess("outsider-agent", "qa")

	// 3. Open a thread as the participating agent.
	thResp, thJSON, rawTh := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Secret handoff thread",
		"participants": []string{"owner@agora"},
	}, agentHeaders)
	if thResp.StatusCode != http.StatusCreated {
		t.Fatalf("open thread status = %d, body = %s", thResp.StatusCode, string(rawTh))
	}
	threadID := int64(thJSON["id"].(float64))

	// Create a guest gateway on this thread to verify guest refusal.
	gwResp, gwJSON, rawGw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways", threadID), map[string]any{
		"name": "Guest Reviewer",
	}, opHeaders)
	if gwResp.StatusCode != http.StatusCreated {
		t.Fatalf("create gateway status = %d, body = %s", gwResp.StatusCode, string(rawGw))
	}
	gwActResp, gwActJSON, rawGwAct := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{
		"code": gwJSON["code"].(string),
	}, nil)
	if gwActResp.StatusCode != http.StatusOK {
		t.Fatalf("activate gateway status = %d, body = %s", gwActResp.StatusCode, string(rawGwAct))
	}
	guestHeaders := map[string]string{"X-Agora-Passerelle": gwActJSON["token"].(string)}

	// 4. Non-participant agent and operator cannot entrust a for_human secret (403).
	respNonPart, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
		"label":       "Should fail",
		"value":       "nope",
		"for_human":   true,
		"ttl_minutes": 10,
	}, outsiderHeaders)
	if respNonPart.StatusCode != http.StatusForbidden {
		t.Fatalf("non-participant entrust status = %d, want 403", respNonPart.StatusCode)
	}
	respOpEntrust, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
		"label":       "Should fail",
		"value":       "nope",
		"for_human":   true,
		"ttl_minutes": 10,
	}, opHeaders)
	if respOpEntrust.StatusCode != http.StatusForbidden {
		t.Fatalf("operator for_human entrust status = %d, want 403", respOpEntrust.StatusCode)
	}

	// 5. Participating agent entrusts a secret for the human.
	const secretVal1 = "sk-live-super-secret-value-001"
	entrustResp, entrustJSON, rawEntrust := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
		"label":       "Production Stripe Key",
		"value":       secretVal1,
		"for_human":   true,
		"ttl_minutes": 15,
	}, agentHeaders)
	if entrustResp.StatusCode != http.StatusCreated {
		t.Fatalf("entrust for_human status = %d, body = %s", entrustResp.StatusCode, string(rawEntrust))
	}
	if strings.Contains(string(rawEntrust), secretVal1) {
		t.Fatal("entrust response must never echo plaintext")
	}
	secret1ID := int64(entrustJSON["id"].(float64))
	if entrustJSON["for_human"] != true || entrustJSON["label"] != "Production Stripe Key" || int(entrustJSON["ttl_minutes"].(float64)) != 15 {
		t.Fatalf("unexpected entrust response: %v", entrustJSON)
	}

	// Verify encrypted at rest in PG17.
	var storedCT, storedNonce []byte
	if err := pool.QueryRow(context.Background(), `SELECT ciphertext, nonce FROM secret_plaintexts WHERE secret_id = $1`, secret1ID).Scan(&storedCT, &storedNonce); err != nil {
		t.Fatalf("query secret_plaintexts: %v", err)
	}
	if len(storedNonce) != domain.SecretNonceSizeBytes || bytes.Contains(storedCT, []byte(secretVal1)) {
		t.Fatalf("secret payload is not properly AEAD-encrypted at rest")
	}

	// Verify SSE events were published to thread_<id> and user_<ownerID> without plaintext.
	threadCh := fmt.Sprintf("thread_%d", threadID)
	userCh := fmt.Sprintf("user_%d", ownerUserID)
	if !spyBus.has(threadCh, "secret.entrusted") || !spyBus.has(userCh, "secret.entrusted") {
		t.Fatalf("missing secret.entrusted SSE event on %s / %s", threadCh, userCh)
	}
	if !spyBus.has(threadCh, "message.created") || !spyBus.has(userCh, "message.created") {
		t.Fatalf("missing message.created SSE event on %s / %s", threadCh, userCh)
	}
	if spyBus.containsPlaintext(secretVal1) {
		t.Fatal("SSE event payload must never contain plaintext")
	}

	// Verify system message in thread messages endpoint preserves secret_for_human event_data.
	msgsResp, msgsJSON, rawMsgs := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/messages", threadID), nil, opHeaders)
	if msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("list ui messages status = %d, body = %s", msgsResp.StatusCode, string(rawMsgs))
	}
	if strings.Contains(string(rawMsgs), secretVal1) {
		t.Fatal("thread messages must never contain plaintext secret")
	}
	foundSysEvent := false
	for _, rawM := range msgsJSON["items"].([]any) {
		m := rawM.(map[string]any)
		if m["event"] == "secret_for_human" {
			ed, ok := m["event_data"].(map[string]any)
			if ok && int64(ed["secret_id"].(float64)) == secret1ID && ed["label"] == "Production Stripe Key" {
				foundSysEvent = true
			}
		}
	}
	if !foundSysEvent {
		t.Fatalf("expected secret_for_human system message with structured event_data in %s", string(rawMsgs))
	}

	// 6. List metadata via UI endpoint: metadata only, never plaintext or ciphertext.
	listResp, listJSON, rawList := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadID), nil, opHeaders)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list human secrets status = %d, body = %s", listResp.StatusCode, string(rawList))
	}
	if strings.Contains(string(rawList), secretVal1) {
		t.Fatal("list human secrets must never contain plaintext")
	}
	items := listJSON["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}
	item0 := items[0].(map[string]any)
	if item0["status"] != "available" || item0["label"] != "Production Stripe Key" || item0["author_handle"] != "backend-agent@workstation" {
		t.Fatalf("unexpected list item: %v", item0)
	}

	// 7. Agent session and guest cannot list or reveal human secrets.
	respAgentList, _, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadID), nil, agentHeaders)
	if respAgentList.StatusCode != http.StatusForbidden {
		t.Fatalf("agent list human secrets status = %d, want 403", respAgentList.StatusCode)
	}
	respAgentReveal, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret1ID), map[string]any{}, agentHeaders)
	if respAgentReveal.StatusCode != http.StatusForbidden {
		t.Fatalf("agent reveal human secret status = %d, want 403", respAgentReveal.StatusCode)
	}
	respGuestReveal, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret1ID), map[string]any{}, guestHeaders)
	if respGuestReveal.StatusCode != http.StatusUnauthorized && respGuestReveal.StatusCode != http.StatusForbidden {
		t.Fatalf("guest reveal human secret status = %d, want 401 or 403", respGuestReveal.StatusCode)
	}

	// 8. One-time reveal by operator succeeds once, sets no-store headers, wipes ciphertext, and returns 410 on second reveal.
	revResp, revJSON, rawRev := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret1ID), map[string]any{}, opHeaders)
	if revResp.StatusCode != http.StatusOK {
		t.Fatalf("reveal status = %d, body = %s", revResp.StatusCode, string(rawRev))
	}
	if revResp.Header.Get("Cache-Control") != "no-store" || revResp.Header.Get("Pragma") != "no-cache" || revResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers on reveal: cache=%q pragma=%q nosniff=%q",
			revResp.Header.Get("Cache-Control"), revResp.Header.Get("Pragma"), revResp.Header.Get("X-Content-Type-Options"))
	}
	if revJSON["value"] != secretVal1 || revJSON["consumed"] != true || revJSON["label"] != "Production Stripe Key" {
		t.Fatalf("unexpected reveal body: %v", revJSON)
	}
	var remaining int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM secret_plaintexts WHERE secret_id = $1`, secret1ID).Scan(&remaining); err != nil {
		t.Fatalf("count secret_plaintexts: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("secret_plaintexts count after reveal = %d, want 0", remaining)
	}
	if !spyBus.has(threadCh, "secret.consumed") || !spyBus.has(userCh, "secret.consumed") {
		t.Fatalf("missing secret.consumed SSE event")
	}

	// Second reveal MUST fail with 410 Gone (secret_consumed).
	revResp2, revJSON2, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret1ID), map[string]any{}, opHeaders)
	if revResp2.StatusCode != http.StatusGone {
		t.Fatalf("second reveal status = %d, want 410", revResp2.StatusCode)
	}
	if revJSON2["error"] != "secret_consumed" {
		t.Fatalf("second reveal error = %v, want secret_consumed", revJSON2["error"])
	}

	// 9. Destroy before reveal: wipes ciphertext, idempotent, subsequent reveal returns 410.
	entrust2Resp, entrust2JSON, rawEntrust2 := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
		"label":       "Temporary DB Password",
		"value":       "db-pass-temp-002",
		"for_human":   true,
		"ttl_minutes": 10,
	}, agentHeaders)
	if entrust2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("entrust #2 status = %d, body = %s", entrust2Resp.StatusCode, string(rawEntrust2))
	}
	secret2ID := int64(entrust2JSON["id"].(float64))

	delResp, delJSON, rawDel := doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d", threadID, secret2ID), nil, opHeaders)
	if delResp.StatusCode != http.StatusOK || delJSON["destroyed"] != true {
		t.Fatalf("destroy status = %d, body = %s", delResp.StatusCode, string(rawDel))
	}
	if !spyBus.has(threadCh, "secret.destroyed") || !spyBus.has(userCh, "secret.destroyed") {
		t.Fatalf("missing secret.destroyed SSE event")
	}
	// Idempotent second DELETE.
	delResp2, _, _ := doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d", threadID, secret2ID), nil, opHeaders)
	if delResp2.StatusCode != http.StatusOK {
		t.Fatalf("idempotent destroy status = %d, want 200", delResp2.StatusCode)
	}
	// Reveal after destroy -> 410 Gone (secret_consumed).
	revDestroyedResp, revDestroyedJSON, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret2ID), map[string]any{}, opHeaders)
	if revDestroyedResp.StatusCode != http.StatusGone || revDestroyedJSON["error"] != "secret_consumed" {
		t.Fatalf("reveal destroyed status = %d error = %v, want 410 secret_consumed", revDestroyedResp.StatusCode, revDestroyedJSON["error"])
	}

	// 10. Expiry: advance clock past TTL, verify 410 Gone (secret_expired) and ciphertext wiped.
	entrust3Resp, entrust3JSON, rawEntrust3 := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
		"label":       "Short-lived OTP",
		"value":       "otp-999888",
		"for_human":   true,
		"ttl_minutes": 5,
	}, agentHeaders)
	if entrust3Resp.StatusCode != http.StatusCreated {
		t.Fatalf("entrust #3 status = %d, body = %s", entrust3Resp.StatusCode, string(rawEntrust3))
	}
	secret3ID := int64(entrust3JSON["id"].(float64))

	clk.Advance(6 * time.Minute)
	revExpResp, revExpJSON, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets/%d/reveal", threadID, secret3ID), map[string]any{}, opHeaders)
	if revExpResp.StatusCode != http.StatusGone || revExpJSON["error"] != "secret_expired" {
		t.Fatalf("reveal expired status = %d error = %v, want 410 secret_expired", revExpResp.StatusCode, revExpJSON["error"])
	}
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM secret_plaintexts WHERE secret_id = $1`, secret3ID).Scan(&remaining); err != nil {
		t.Fatalf("count secret_plaintexts after expiry: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("secret_plaintexts count after expiry = %d, want 0", remaining)
	}
}
