package httpapi_test

import (
	"bufio"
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
	"agora/server/internal/ports"
)

// sealingTestEventBus is a thread-safe in-memory EventBus for real-time SSE sealing assertions.
type sealingTestEventBus struct {
	mu   sync.Mutex
	subs map[string]map[*sealingTestSub]struct{}
}

type sealingTestSub struct {
	bus      *sealingTestEventBus
	channels []string
	ch       chan ports.Event
	once     sync.Once
}

func newSealingTestEventBus() *sealingTestEventBus {
	return &sealingTestEventBus{
		subs: make(map[string]map[*sealingTestSub]struct{}),
	}
}

func (b *sealingTestEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	ev.Channel = channel
	b.mu.Lock()
	targets := make([]*sealingTestSub, 0, len(b.subs[channel]))
	for sub := range b.subs[channel] {
		targets = append(targets, sub)
	}
	b.mu.Unlock()
	for _, sub := range targets {
		select {
		case sub.ch <- ev:
		default:
		}
	}
	return nil
}

func (b *sealingTestEventBus) Subscribe(_ context.Context, channels ...string) (ports.Subscription, error) {
	sub := &sealingTestSub{
		bus:      b,
		channels: append([]string(nil), channels...),
		ch:       make(chan ports.Event, 64),
	}
	b.mu.Lock()
	for _, ch := range channels {
		if b.subs[ch] == nil {
			b.subs[ch] = make(map[*sealingTestSub]struct{})
		}
		b.subs[ch][sub] = struct{}{}
	}
	b.mu.Unlock()
	return sub, nil
}

func (s *sealingTestSub) Events() <-chan ports.Event { return s.ch }

func (s *sealingTestSub) Close() error {
	s.once.Do(func() {
		s.bus.mu.Lock()
		for _, ch := range s.channels {
			delete(s.bus.subs[ch], s)
		}
		s.bus.mu.Unlock()
		close(s.ch)
	})
	return nil
}

func TestMultiUserPartnerSealingAndSSEIsolationPG17(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := newSealingTestEventBus()

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	projectsRepo := postgres.NewProjectsRepo(pool)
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
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	deps := httpapi.Dependencies{
		Version:              "test",
		Clock:                clk,
		Logger:               logger,
		DB:                   pool,
		EventBus:             bus,
		Ephemeral:            ephemeral,
		Auth:                 authSvc,
		Enrollment:           enrollSvc,
		Machines:             machineSvc,
		Sessions:             sessionSvc,
		Messaging:            messagingSvc,
		Content:              contentSvc,
		Orchestration:        orchSvc,
		Projects:             projectsSvc,
		UI:                   uiSvc,
		SSEHeartbeatInterval: 200 * time.Millisecond,
		PasskeyRPID:          "localhost",
		PasskeyOrigin:        "https://localhost",
	}
	router := httpapi.NewRouter(deps)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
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
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		_ = json.Unmarshal(rawResp, &parsed)
		return resp, parsed, string(rawResp)
	}

	ctx := context.Background()

	// --- Step 1: Seed User 1 (owner) with private data (thread, message, doc, machine, session, quota, project) ---
	owner, err := authRepo.CreateUser(ctx, domain.User{
		Login:         "owner-alpha",
		DisplayName:   "Owner Alpha",
		Email:         "owner-alpha@example.test",
		PlatformAdmin: true,
		State:         "active",
		CreatedAt:     clk.Now(),
	})
	if err != nil {
		t.Fatalf("create owner user: %v", err)
	}
	const ownerToken = "owner-alpha-ui-session-token-123456"
	ownerTokenHash := sha256.Sum256([]byte(ownerToken))
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, hex.EncodeToString(ownerTokenHash[:]), owner.ID, clk.Now(), clk.Now().Add(24*time.Hour)); err != nil {
		t.Fatalf("insert owner ui session: %v", err)
	}
	ownerHeaders := map[string]string{
		"Cookie":            fmt.Sprintf("agora_interface=%s", ownerToken),
		"X-Agora-Interface": "1",
	}

	// Owner's private machine, agent, active session, quota account, and project.
	const (
		privateMachineName = "owner-secret-box"
		privateAgentName   = "helper-bot"
		privateSessionCode = "sec99"
		privateQuotaLabel  = "owner-secret-quota-acct"
		privateProjectName = "owner-secret-repo"
		privateThreadSubj  = "Owner Private Secret Thread"
		privateMsgSecret   = "TOP_SECRET_OWNER_PAYLOAD_9911"
		privateDocTitle    = "Owner Private Blueprint Doc"
		thirdPartyEmail    = "third-party-secret@example.test"
	)

	var ownerMachineID, ownerAgentID, ownerAgentSessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, $2, 'machine', FALSE, FALSE)
		RETURNING id
	`, owner.ID, privateMachineName).Scan(&ownerMachineID); err != nil {
		t.Fatalf("insert owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'claude', $2, $3, NULL)
		RETURNING id
	`, ownerMachineID, privateAgentName, privateProjectName).Scan(&ownerAgentID); err != nil {
		t.Fatalf("insert owner agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, adapter, code, role, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'claude', $2, 'lead', 'push', $3, $3)
		RETURNING id
	`, ownerAgentID, privateSessionCode, clk.Now()).Scan(&ownerAgentSessionID); err != nil {
		t.Fatalf("insert owner session: %v", err)
	}

	var quotaAcctID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities)
		VALUES ($1, 'claude', $2, 'subscription', 'claude:secret', '{}'::jsonb)
		RETURNING id
	`, owner.ID, privateQuotaLabel).Scan(&quotaAcctID); err != nil {
		t.Fatalf("insert owner tool account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO quotas (tool_account_id, scope, window_name, utilization, measured_at, source, reliability)
		VALUES ($1, 'global', '5h', 42.0, $2, 'connector', 'official')
	`, quotaAcctID, clk.Now()); err != nil {
		t.Fatalf("insert owner quota: %v", err)
	}

	// Register owner's private project via API.
	projResp, _, projRaw := doJSON(http.MethodPost, "/api/v3/projects", map[string]any{
		"display_name": privateProjectName,
		"remote":       "git@forge.local:owner/" + privateProjectName + ".git",
		"role":         "Private internal repository",
	}, ownerHeaders)
	if projResp.StatusCode != http.StatusCreated && projResp.StatusCode != http.StatusOK {
		t.Fatalf("create owner project status=%d body=%s", projResp.StatusCode, projRaw)
	}

	// Owner creates a private personal thread, posts a private message, and attaches a private deck.
	privThResp, privThBody, privThRaw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": privateThreadSubj,
	}, ownerHeaders)
	if privThResp.StatusCode != http.StatusCreated {
		t.Fatalf("create private thread status=%d body=%s", privThResp.StatusCode, privThRaw)
	}
	privateThreadID := int64(privThBody["id"].(float64))

	privMsgResp, _, privMsgRaw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": privateThreadID,
		"content":   privateMsgSecret,
	}, ownerHeaders)
	if privMsgResp.StatusCode != http.StatusCreated {
		t.Fatalf("post private message status=%d body=%s", privMsgResp.StatusCode, privMsgRaw)
	}

	var privDeckID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, nature, audience, owner_agent, created_at)
		VALUES ($1, $2, 'read', 'human', $3, $4)
		RETURNING id
	`, privateThreadID, privateDocTitle, ownerAgentID, clk.Now()).Scan(&privDeckID); err != nil {
		t.Fatalf("insert private deck: %v", err)
	}

	// --- Step 2: Owner creates organization, shared team, shared thread, and invitations ---
	var orgID, sharedTeamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at)
		VALUES ('Shared Studio', $1)
		RETURNING id
	`, clk.Now()).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'owner', $3)
	`, orgID, owner.ID, clk.Now()); err != nil {
		t.Fatalf("insert owner membership: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Partner Team', TRUE, $2)
		RETURNING id
	`, orgID, clk.Now()).Scan(&sharedTeamID); err != nil {
		t.Fatalf("insert shared team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id)
		VALUES ($1, $2)
	`, sharedTeamID, owner.ID); err != nil {
		t.Fatalf("insert owner team membership: %v", err)
	}

	// Create a shared team thread.
	sharedThResp, sharedThBody, sharedThRaw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Shared Team Workspace",
		"team_id": sharedTeamID,
	}, ownerHeaders)
	if sharedThResp.StatusCode != http.StatusCreated {
		t.Fatalf("create shared team thread status=%d body=%s", sharedThResp.StatusCode, sharedThRaw)
	}
	sharedThreadID := int64(sharedThBody["id"].(float64))

	// Create invitation for User 2 into the shared team.
	invResp, invBody, invRaw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID), map[string]any{
		"role":    "member",
		"team_id": sharedTeamID,
		"email":   "partner-beta@example.test",
		"label":   "Partner Account",
	}, ownerHeaders)
	if invResp.StatusCode != http.StatusCreated {
		t.Fatalf("create partner invitation status=%d body=%s", invResp.StatusCode, invRaw)
	}
	inviteCode, _ := invBody["code"].(string)
	if strings.TrimSpace(inviteCode) == "" {
		t.Fatalf("expected invitation code in response: %s", invRaw)
	}

	// Create a second pending invitation for a 3rd party to verify non-admin members don't see it.
	inv3Resp, _, inv3Raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID), map[string]any{
		"role":    "member",
		"team_id": sharedTeamID,
		"email":   thirdPartyEmail,
	}, ownerHeaders)
	if inv3Resp.StatusCode != http.StatusCreated {
		t.Fatalf("create third-party invitation status=%d body=%s", inv3Resp.StatusCode, inv3Raw)
	}

	// --- Step 3: Unauthenticated User 2 previews and accepts the invitation ---
	prevResp, prevBody, prevRaw := doJSON(http.MethodPost, "/api/v3/ui/invitations/preview", map[string]any{
		"code": inviteCode,
	}, map[string]string{"X-Agora-Interface": "1"})
	if prevResp.StatusCode != http.StatusOK {
		t.Fatalf("preview invitation status=%d body=%s", prevResp.StatusCode, prevRaw)
	}
	if prevBody["organization"] != "Shared Studio" {
		t.Fatalf("preview organization = %v, want Shared Studio", prevBody["organization"])
	}

	accResp, accBody, accRaw := doJSON(http.MethodPost, "/api/v3/ui/invitations/accept", map[string]any{
		"code":          inviteCode,
		"display_name":  "Partner Beta",
		"personal_code": "partner-secret-passphrase-2026",
	}, map[string]string{"X-Agora-Interface": "1"})
	if accResp.StatusCode != http.StatusOK && accResp.StatusCode != http.StatusCreated {
		t.Fatalf("accept invitation status=%d body=%s", accResp.StatusCode, accRaw)
	}
	var partnerCookie string
	for _, c := range accResp.Cookies() {
		if c.Name == "agora_interface" && c.Value != "" {
			partnerCookie = c.Value
			break
		}
	}
	if partnerCookie == "" {
		t.Fatalf("expected agora_interface cookie on invitation accept; cookies=%v body=%s", accResp.Cookies(), accRaw)
	}
	partnerUserMap, _ := accBody["user"].(map[string]any)
	partnerUserID := int64(partnerUserMap["id"].(float64))
	if partnerUserID <= 0 || partnerUserID == owner.ID {
		t.Fatalf("unexpected partner user id=%d (owner=%d)", partnerUserID, owner.ID)
	}
	partnerHeaders := map[string]string{
		"Cookie":            fmt.Sprintf("agora_interface=%s", partnerCookie),
		"X-Agora-Interface": "1",
	}

	// --- Step 4: User 2 opens SSE stream; verify ZERO private leaks and delivery of shared team events ---
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/v3/ui/events", nil)
	if err != nil {
		t.Fatalf("new sse request: %v", err)
	}
	sseReq.Header.Set("Cookie", fmt.Sprintf("agora_interface=%s", partnerCookie))
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("open sse stream: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		rawErr, _ := io.ReadAll(sseResp.Body)
		t.Fatalf("SSE status=%d body=%s", sseResp.StatusCode, string(rawErr))
	}

	type sseFrame struct {
		event string
		data  string
	}
	frames := make(chan sseFrame, 32)
	go func() {
		reader := bufio.NewReader(sseResp.Body)
		var curEvent, curData string
		for {
			line, rErr := reader.ReadString('\n')
			if rErr != nil {
				close(frames)
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if curEvent != "" || curData != "" {
					frames <- sseFrame{event: curEvent, data: curData}
					curEvent, curData = "", ""
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				curEvent = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				curData = strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	// Read initial connected frame and verify scoped channels only.
	select {
	case f := <-frames:
		if f.event != "connected" {
			t.Fatalf("first SSE event = %q, want connected", f.event)
		}
		if strings.Contains(f.data, "ui_global") {
			t.Fatalf("SSE connected channels must not include ui_global: %s", f.data)
		}
		if strings.Contains(f.data, fmt.Sprintf("user_%d", owner.ID)) {
			t.Fatalf("SSE connected channels must not include owner channel: %s", f.data)
		}
		if !strings.Contains(f.data, fmt.Sprintf("user_%d", partnerUserID)) || !strings.Contains(f.data, fmt.Sprintf("team_%d", sharedTeamID)) {
			t.Fatalf("SSE connected channels missing partner user or shared team channel: %s", f.data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE connected frame")
	}

	// Owner posts a message in Owner's PRIVATE thread -> Partner MUST NOT receive any SSE frame.
	privMsg2Resp, _, privMsg2Raw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": privateThreadID,
		"content":   "SECOND_PRIVATE_MESSAGE_DO_NOT_LEAK",
	}, ownerHeaders)
	if privMsg2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("post second private message status=%d body=%s", privMsg2Resp.StatusCode, privMsg2Raw)
	}

	select {
	case leaked, ok := <-frames:
		if ok {
			t.Fatalf("SECURITY LEAK: Partner received SSE frame for Owner's private thread: event=%q data=%s", leaked.event, leaked.data)
		}
	case <-time.After(350 * time.Millisecond):
		// Expected: no frame received for private thread.
	}

	// Owner posts a message in the SHARED team thread -> Partner MUST receive the SSE frame!
	sharedMsgResp, sharedMsgBody, sharedMsgRaw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": sharedThreadID,
		"content":   "Hello partner in our shared team thread!",
	}, ownerHeaders)
	if sharedMsgResp.StatusCode != http.StatusCreated {
		t.Fatalf("post shared team message status=%d body=%s", sharedMsgResp.StatusCode, sharedMsgRaw)
	}
	sharedMsgMap, _ := sharedMsgBody["message"].(map[string]any)
	sharedMsgID := int64(sharedMsgMap["id"].(float64))

	select {
	case f, ok := <-frames:
		if !ok {
			t.Fatal("SSE stream closed before shared team message frame arrived")
		}
		if f.event != "agora.change" {
			t.Fatalf("SSE event = %q, want agora.change", f.event)
		}
		var env map[string]any
		if err := json.Unmarshal([]byte(f.data), &env); err != nil {
			t.Fatalf("unmarshal SSE frame: %v", err)
		}
		payload, _ := env["payload"].(map[string]any)
		gotTID := int64(payload["thread_id"].(float64))
		gotMID := int64(payload["message_id"].(float64))
		if gotTID != sharedThreadID || gotMID != sharedMsgID {
			t.Fatalf("SSE frame thread_id=%d message_id=%d, want thread_id=%d message_id=%d", gotTID, gotMID, sharedThreadID, sharedMsgID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE frame on shared team message")
	}
	sseCancel()

	// --- Step 5: User 2 hits ALL UI endpoints; assert 200 OK and ZERO leakage of User 1's private data ---
	forbiddenSecrets := []string{
		privateThreadSubj,
		privateMsgSecret,
		privateDocTitle,
		privateMachineName,
		privateSessionCode,
		privateQuotaLabel,
		privateProjectName,
		thirdPartyEmail,
	}

	uiEndpoints := []string{
		"/api/v3/ui/me",
		"/api/v3/ui/me/display",
		"/api/v3/ui/for-you",
		"/api/v3/ui/overview",
		"/api/v3/threads",
		"/api/v3/ui/documents",
		"/api/v3/ui/sessions",
		"/api/v3/ui/machines",
		"/api/v3/ui/quotas",
		"/api/v3/ui/usage",
		"/api/v3/ui/projects",
		"/api/v3/projects",
		"/api/v3/ui/people",
		"/api/v3/ui/availabilities",
		fmt.Sprintf("/api/v3/ui/teams/%d/agents", sharedTeamID),
	}

	for _, ep := range uiEndpoints {
		resp, _, raw := doJSON(http.MethodGet, ep, nil, partnerHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Partner GET %s status=%d, want 200; body=%s", ep, resp.StatusCode, raw)
		}
		for _, secret := range forbiddenSecrets {
			if strings.Contains(raw, secret) {
				t.Fatalf("SECURITY LEAK: Partner GET %s leaked secret %q; body=%s", ep, secret, raw)
			}
		}
	}

	// Verify GET /api/v3/threads includes the shared team thread and NOT the private thread.
	thListResp, thListBody, thListRaw := doJSON(http.MethodGet, "/api/v3/threads", nil, partnerHeaders)
	if thListResp.StatusCode != http.StatusOK {
		t.Fatalf("Partner GET /api/v3/threads status=%d body=%s", thListResp.StatusCode, thListRaw)
	}
	thItems, _ := thListBody["items"].([]any)
	foundShared := false
	for _, rawItem := range thItems {
		item, _ := rawItem.(map[string]any)
		tid := int64(item["id"].(float64))
		if tid == privateThreadID {
			t.Fatalf("SECURITY LEAK: Partner GET /api/v3/threads included owner's private thread %d", privateThreadID)
		}
		if tid == sharedThreadID {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatalf("Partner GET /api/v3/threads missing shared team thread %d; body=%s", sharedThreadID, thListRaw)
	}

	// Direct access to Owner's private thread must return 403 or 404.
	for _, directPath := range []string{
		fmt.Sprintf("/api/v3/threads/%d", privateThreadID),
		fmt.Sprintf("/api/v3/threads/%d/messages", privateThreadID),
	} {
		resp, _, raw := doJSON(http.MethodGet, directPath, nil, partnerHeaders)
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
			t.Fatalf("Partner direct GET %s status=%d, want 403 or 404; body=%s", directPath, resp.StatusCode, raw)
		}
	}

	// --- Step 6: Owner makes an agent available to the shared team; Partner sees it, creates a team thread, posts, and Owner reads it ---
	avResp, _, avRaw := doJSON(http.MethodPost, "/api/v3/ui/availabilities", map[string]any{
		"agent":     privateAgentName + "@" + privateMachineName,
		"team_id":   sharedTeamID,
		"direction": "both",
	}, ownerHeaders)
	if avResp.StatusCode != http.StatusCreated && avResp.StatusCode != http.StatusOK {
		t.Fatalf("Owner create availability status=%d body=%s", avResp.StatusCode, avRaw)
	}

	taResp, taBody, taRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", sharedTeamID), nil, partnerHeaders)
	if taResp.StatusCode != http.StatusOK {
		t.Fatalf("Partner GET team agents status=%d body=%s", taResp.StatusCode, taRaw)
	}
	taItems, _ := taBody["items"].([]any)
	const wantPartnerPublicAgent = "agent of Owner Alpha · Claude Code"
	if strings.Contains(taRaw, privateAgentName) {
		t.Fatalf("SECURITY LEAK: Partner team agents response leaked raw agent name %q: %s", privateAgentName, taRaw)
	}
	foundAvailAgent := false
	for _, rawAg := range taItems {
		ag, _ := rawAg.(map[string]any)
		if ag["name"] == wantPartnerPublicAgent {
			foundAvailAgent = true
			break
		}
	}
	if !foundAvailAgent {
		t.Fatalf("Partner did not see masked available agent %q in team agents response: %s", wantPartnerPublicAgent, taRaw)
	}

	// Partner creates a new thread in the shared team (with 0 machines and 0 agents of their own).
	partnerThResp, partnerThBody, partnerThRaw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Partner Initiated Team Thread",
		"team_id": sharedTeamID,
	}, partnerHeaders)
	if partnerThResp.StatusCode != http.StatusCreated {
		t.Fatalf("Partner create team thread status=%d body=%s", partnerThResp.StatusCode, partnerThRaw)
	}
	partnerThreadID := int64(partnerThBody["id"].(float64))

	// Partner posts a message in that thread.
	const partnerGreeting = "Hi team, partner account is live!"
	partnerMsgResp, _, partnerMsgRaw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": partnerThreadID,
		"content":   partnerGreeting,
	}, partnerHeaders)
	if partnerMsgResp.StatusCode != http.StatusCreated {
		t.Fatalf("Partner post message status=%d body=%s", partnerMsgResp.StatusCode, partnerMsgRaw)
	}

	// Owner reads Partner's message in the shared team thread.
	ownerReadResp, _, ownerReadRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", partnerThreadID), nil, ownerHeaders)
	if ownerReadResp.StatusCode != http.StatusOK {
		t.Fatalf("Owner read partner thread messages status=%d body=%s", ownerReadResp.StatusCode, ownerReadRaw)
	}
	if !strings.Contains(ownerReadRaw, partnerGreeting) {
		t.Fatalf("Owner did not see partner message %q; body=%s", partnerGreeting, ownerReadRaw)
	}
}
