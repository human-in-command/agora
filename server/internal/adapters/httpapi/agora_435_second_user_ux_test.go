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
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestSecondUserDisplayNameLiveActivityAndOverviewIsolationPG17(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC))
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

	rt := httpapi.NewRouter(deps)
	srv := httptest.NewServer(rt)
	defer srv.Close()

	client := srv.Client()
	ctx := context.Background()

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, r)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet && strings.HasPrefix(path, "/api/v3/ui/") {
			req.Header.Set("X-Agora-Interface", "1")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawBytes, _ := io.ReadAll(resp.Body)
		raw := string(rawBytes)
		var out map[string]any
		_ = json.Unmarshal(rawBytes, &out)
		return resp, out, raw
	}

	// Bootstrap Owner (User 1)
	resp, _, raw := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":         "owner1",
		"display_name":  "Primary Owner",
		"email":         "owner1@example.test",
		"personal_code": "OwnerUxPass1234!",
	}, nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("setup owner status=%d body=%s", resp.StatusCode, raw)
	}
	var ownerCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "agora_interface" {
			ownerCookie = c
			break
		}
	}
	if ownerCookie == nil {
		t.Fatalf("expected owner session cookie")
	}
	ownerHeaders := map[string]string{"Cookie": ownerCookie.String(), "X-Agora-Interface": "1"}

	var ownerUserID, orgID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner1'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("query owner user id: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM organizations ORDER BY id ASC LIMIT 1`).Scan(&orgID); err != nil {
		t.Fatalf("query org id: %v", err)
	}

	// Create a shared team in the organization
	var sharedTeamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Shared Studio', FALSE, $2)
		RETURNING id
	`, orgID, clk.Now().UTC()).Scan(&sharedTeamID); err != nil {
		t.Fatalf("insert shared team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id)
		VALUES ($1, $2)
	`, sharedTeamID, ownerUserID); err != nil {
		t.Fatalf("insert owner team membership: %v", err)
	}

	// Create invitation and accept as User 2 with distinct login vs display_name
	invResp, invBody, invRaw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/invitations", orgID), map[string]any{
		"role":    "member",
		"team_id": sharedTeamID,
	}, ownerHeaders)
	if invResp.StatusCode != http.StatusCreated && invResp.StatusCode != http.StatusOK {
		t.Fatalf("create invitation status=%d body=%s", invResp.StatusCode, invRaw)
	}
	invCode, _ := invBody["code"].(string)
	if strings.TrimSpace(invCode) == "" {
		t.Fatalf("expected invitation code: %s", invRaw)
	}

	const partnerLogin = "collab-login"
	const partnerDisplayName = "Chosen Collaborator"
	accResp, _, accRaw := doJSON(http.MethodPost, "/api/v3/ui/invitations/accept", map[string]any{
		"code":          invCode,
		"login":         partnerLogin,
		"display_name":  partnerDisplayName,
		"personal_code": "CollabUxPass1234!",
	}, nil)
	if accResp.StatusCode != http.StatusOK && accResp.StatusCode != http.StatusCreated {
		t.Fatalf("accept invitation status=%d body=%s", accResp.StatusCode, accRaw)
	}
	var partnerCookie *http.Cookie
	for _, c := range accResp.Cookies() {
		if c.Name == "agora_interface" {
			partnerCookie = c
			break
		}
	}
	if partnerCookie == nil {
		t.Fatalf("expected partner session cookie")
	}
	partnerHeaders := map[string]string{"Cookie": partnerCookie.String(), "X-Agora-Interface": "1"}

	// Enroll User 1's machine and create two sessions:
	//   - sharedSessID: participates in the shared team thread
	//   - privateSessID: participates ONLY in User 1's private thread
	const machineRawToken = "owner-machine-ux-token-secret"
	machHash := sha256.Sum256([]byte(machineRawToken))
	machHeaders := map[string]string{"X-Agora-Token": machineRawToken}

	var machineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, 'owner-workstation', 'machine', FALSE, FALSE)
		RETURNING id
	`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("insert owner machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, machineID, hex.EncodeToString(machHash[:]), clk.Now().UTC()); err != nil {
		t.Fatalf("insert owner machine token: %v", err)
	}

	var sharedAgentID, privateAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'claude', 'shared-worker', 'shared-repo', NULL)
		RETURNING id
	`, machineID).Scan(&sharedAgentID); err != nil {
		t.Fatalf("insert shared agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'claude', 'private-worker', 'secret-repo', NULL)
		RETURNING id
	`, machineID).Scan(&privateAgentID); err != nil {
		t.Fatalf("insert private agent: %v", err)
	}

	const sharedSessCode = "shr10"
	const privateSessCode = "prv99"
	const secretCwd = "/srv/private/top-secret-path"
	const secretKey = "sess-secret-key-xyz"

	var sharedSessID, privateSessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, session_key, cwd, pid, started_at, last_seen_at, deliverer, deliverer_at)
		VALUES ($1, $2, 'Shared Helper', 'claude', 'push', $3, $4, 4242, $5, $5, 'connector', $5)
		RETURNING id
	`, sharedAgentID, sharedSessCode, secretKey, secretCwd, clk.Now().UTC()).Scan(&sharedSessID); err != nil {
		t.Fatalf("insert shared session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, session_key, cwd, pid, started_at, last_seen_at, deliverer, deliverer_at)
		VALUES ($1, $2, 'Private Secret Role', 'claude', 'push', 'prv-key', '/srv/private/other', 9999, $3, $3, 'connector', $3)
		RETURNING id
	`, privateAgentID, privateSessCode, clk.Now().UTC()).Scan(&privateSessID); err != nil {
		t.Fatalf("insert private session: %v", err)
	}

	// Create shared team thread and private thread
	sharedThResp, sharedThBody, sharedThRaw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Shared Team Collaboration",
		"team_id": sharedTeamID,
	}, ownerHeaders)
	if sharedThResp.StatusCode != http.StatusCreated && sharedThResp.StatusCode != http.StatusOK {
		t.Fatalf("create shared thread status=%d body=%s", sharedThResp.StatusCode, sharedThRaw)
	}
	sharedThreadID := int64(sharedThBody["id"].(float64))

	privThResp, privThBody, privThRaw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Owner Private Vault",
	}, ownerHeaders)
	if privThResp.StatusCode != http.StatusCreated && privThResp.StatusCode != http.StatusOK {
		t.Fatalf("create private thread status=%d body=%s", privThResp.StatusCode, privThRaw)
	}
	privateThreadID := int64(privThBody["id"].(float64))

	// Add sharedSessID to sharedThreadID and privateSessID to privateThreadID
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4), ($5, $6, $7, 'member', $4)
	`, sharedThreadID, sharedAgentID, sharedSessID, clk.Now().UTC(), privateThreadID, privateAgentID, privateSessID); err != nil {
		t.Fatalf("insert thread participants: %v", err)
	}

	// --- Test 1: Human display_name on messages & participants (not raw login) ---
	postResp, postBody, postRaw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": sharedThreadID,
		"content":   "Hello from the collaborator!",
	}, partnerHeaders)
	if postResp.StatusCode != http.StatusCreated && postResp.StatusCode != http.StatusOK {
		t.Fatalf("partner post message status=%d body=%s", postResp.StatusCode, postRaw)
	}
	postMsg, _ := postBody["message"].(map[string]any)
	postAuthor, _ := postMsg["author"].(map[string]any)
	if got := postAuthor["name"]; got != partnerDisplayName {
		t.Fatalf("POST /api/v3/ui/message author.name = %v, want %q", got, partnerDisplayName)
	}
	if got := postAuthor["display_name"]; got != partnerDisplayName {
		t.Fatalf("POST /api/v3/ui/message author.display_name = %v, want %q", got, partnerDisplayName)
	}
	if got := postAuthor["handle"]; got != partnerLogin+"@agora" {
		t.Fatalf("POST /api/v3/ui/message author.handle = %v, want %q", got, partnerLogin+"@agora")
	}

	// Verify GET /api/v3/threads/{id}/messages returns display_name too
	msgsResp, msgsBody, msgsRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", sharedThreadID), nil, partnerHeaders)
	if msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages status=%d body=%s", msgsResp.StatusCode, msgsRaw)
	}
	msgItems, _ := msgsBody["items"].([]any)
	foundPartnerMsg := false
	for _, rawItem := range msgItems {
		item, _ := rawItem.(map[string]any)
		if item["content"] == "Hello from the collaborator!" {
			author, _ := item["author"].(map[string]any)
			if author["name"] != partnerDisplayName {
				t.Fatalf("GET messages author.name = %v, want %q", author["name"], partnerDisplayName)
			}
			if author["display_name"] != partnerDisplayName {
				t.Fatalf("GET messages author.display_name = %v, want %q", author["display_name"], partnerDisplayName)
			}
			if author["handle"] != partnerLogin+"@agora" {
				t.Fatalf("GET messages author.handle = %v, want %q", author["handle"], partnerLogin+"@agora")
			}
			foundPartnerMsg = true
		}
	}
	if !foundPartnerMsg {
		t.Fatalf("partner message not found in GET /api/v3/threads/%d/messages: %s", sharedThreadID, msgsRaw)
	}

	// --- Test 2: Live working activity in shared thread + SSE + strict isolation ---
	// Open partner SSE stream before connector pushes working activity
	sseCtx, sseCancel := context.WithTimeout(ctx, 5*time.Second)
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/v3/ui/events", nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	sseReq.Header.Set("Cookie", partnerCookie.String())
	sseResp, err := client.Do(sseReq)
	if err != nil {
		t.Fatalf("open partner SSE: %v", err)
	}
	defer sseResp.Body.Close()

	type sseFrame struct {
		event string
		data  string
	}
	frames := make(chan sseFrame, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		var curEvent string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				frames <- sseFrame{event: curEvent, data: strings.TrimSpace(strings.TrimPrefix(line, "data:"))}
			}
		}
	}()

	// Wait for initial connected frame
	select {
	case f := <-frames:
		if f.event != "connected" {
			t.Fatalf("expected connected first, got %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for connected SSE frame")
	}

	// Push connector activity ONLY for User 1's private session first -> User 2 must receive ZERO SSE frames
	privActResp, _, privActRaw := doJSON(http.MethodPut, "/api/v3/connector/activity", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": privateSessID,
				"activity": map[string]any{
					"state":  "working",
					"detail": "tool",
					"since":  clk.Now().UTC().Format(time.RFC3339Nano),
				},
			},
		},
	}, machHeaders)
	if privActResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT private connector activity status=%d body=%s", privActResp.StatusCode, privActRaw)
	}

	select {
	case leaked := <-frames:
		t.Fatalf("SECURITY LEAK: partner SSE received frame for private session activity: %+v", leaked)
	case <-time.After(250 * time.Millisecond):
		// Expected: no frame leaked.
	}

	// Push connector activity for the shared-thread session -> User 2 MUST receive session.activity SSE frame
	shActResp, _, shActRaw := doJSON(http.MethodPut, "/api/v3/connector/activity", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": sharedSessID,
				"activity": map[string]any{
					"state":  "working",
					"detail": "tour",
					"since":  clk.Now().UTC().Format(time.RFC3339Nano),
				},
			},
		},
	}, machHeaders)
	if shActResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT shared connector activity status=%d body=%s", shActResp.StatusCode, shActRaw)
	}

	select {
	case f := <-frames:
		if f.event != "agora.change" || !strings.Contains(f.data, `"session.activity"`) {
			t.Fatalf("expected session.activity SSE frame for shared thread, got %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for session.activity SSE frame on shared thread")
	}
	sseCancel()

	// Check GET /api/v3/activity for User 2: sees sharedSessCode working, does NOT see privateSessCode
	actResp, actBody, actRaw := doJSON(http.MethodGet, "/api/v3/activity", nil, partnerHeaders)
	if actResp.StatusCode != http.StatusOK {
		t.Fatalf("partner GET /api/v3/activity status=%d body=%s", actResp.StatusCode, actRaw)
	}
	if strings.Contains(actRaw, privateSessCode) || strings.Contains(actRaw, "secret-repo") {
		t.Fatalf("SECURITY LEAK: partner GET /api/v3/activity leaked private session: %s", actRaw)
	}
	foundSharedAct := false
	for _, rawM := range actBody["machines"].([]any) {
		mObj, _ := rawM.(map[string]any)
		for _, rawS := range mObj["sessions"].([]any) {
			sObj, _ := rawS.(map[string]any)
			if sObj["code"] == sharedSessCode {
				foundSharedAct = true
				actStateObj, _ := sObj["activity"].(map[string]any)
				if actStateObj["state"] != "working" {
					t.Fatalf("partner /api/v3/activity shared session state = %v, want working", actStateObj["state"])
				}
				if sObj["tokens"] != nil {
					t.Fatalf("SECURITY LEAK: partner /api/v3/activity exposed owner tokens: %v", sObj["tokens"])
				}
			}
		}
	}
	if !foundSharedAct {
		t.Fatalf("partner GET /api/v3/activity missing shared session %s: %s", sharedSessCode, actRaw)
	}

	// Check GET /api/v3/pulse for User 2: sees sharedSessCode, redacts cwd/pid/session_key, excludes privateSessCode
	pulseResp, _, pulseRaw := doJSON(http.MethodGet, "/api/v3/pulse", nil, partnerHeaders)
	if pulseResp.StatusCode != http.StatusOK {
		t.Fatalf("partner GET /api/v3/pulse status=%d body=%s", pulseResp.StatusCode, pulseRaw)
	}
	if !strings.Contains(pulseRaw, sharedSessCode) {
		t.Fatalf("partner GET /api/v3/pulse missing shared session %s: %s", sharedSessCode, pulseRaw)
	}
	if strings.Contains(pulseRaw, privateSessCode) || strings.Contains(pulseRaw, secretCwd) || strings.Contains(pulseRaw, secretKey) {
		t.Fatalf("SECURITY LEAK: partner GET /api/v3/pulse leaked private session or machine internals: %s", pulseRaw)
	}

	// Check GET /api/v3/threads/{id} for User 2: participant includes live activity state + human display_name
	thResp, thBody, thRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", sharedThreadID), nil, partnerHeaders)
	if thResp.StatusCode != http.StatusOK {
		t.Fatalf("partner GET thread detail status=%d body=%s", thResp.StatusCode, thRaw)
	}
	parts, _ := thBody["participants"].([]any)
	foundSharedPart := false
	foundPartnerPart := false
	for _, rawP := range parts {
		pObj, _ := rawP.(map[string]any)
		if pObj["session_role"] == "Shared Helper" && pObj["external"] == true {
			foundSharedPart = true
			if pObj["session_code"] != nil {
				t.Fatalf("foreign thread participant leaked session_code = %v, want nil", pObj["session_code"])
			}
			if pObj["name"] != "agent of Primary Owner · Claude Code" {
				t.Fatalf("foreign thread participant name = %v, want neutral public fallback", pObj["name"])
			}
			pAct, _ := pObj["activity"].(map[string]any)
			if pAct["state"] != "working" {
				t.Fatalf("thread participant activity.state = %v, want working", pAct["state"])
			}
			if pObj["state"] != "busy" {
				t.Fatalf("thread participant state = %v, want busy", pObj["state"])
			}
		}
		if pObj["handle"] == partnerLogin+"@agora" {
			foundPartnerPart = true
			if pObj["name"] != partnerDisplayName || pObj["display_name"] != partnerDisplayName {
				t.Fatalf("thread human participant name/display_name = %v / %v, want %q", pObj["name"], pObj["display_name"], partnerDisplayName)
			}
			if pObj["user_id"] == nil {
				t.Fatalf("human participant is missing user_id: %s", thRaw)
			}
			pres, _ := pObj["presence"].(map[string]any)
			if st, _ := pres["state"].(string); st != "online" && st != "recent" {
				t.Fatalf("human participant presence = %v, want online or recent: %s", pres, thRaw)
			}
			if lmAt, _ := pObj["last_message_at"].(string); lmAt == "" {
				t.Fatalf("human participant missing last_message_at: %v", pObj)
			}
			if lmSince, ok := pObj["last_message_since_s"].(float64); !ok || lmSince < 0 {
				t.Fatalf("human participant invalid last_message_since_s: %v", pObj)
			}
		}
	}
	if !foundSharedPart {
		t.Fatalf("shared session %s not found in thread participants: %s", sharedSessCode, thRaw)
	}
	if !foundPartnerPart {
		t.Fatalf("partner human participant %s not found in thread participants: %s", partnerLogin+"@agora", thRaw)
	}

	// Check GET /api/v3/ui/overview for User 2: includes shared thread and shared session, excludes private thread/session
	ovResp, ovBody, ovRaw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, partnerHeaders)
	if ovResp.StatusCode != http.StatusOK {
		t.Fatalf("partner GET /api/v3/ui/overview status=%d body=%s", ovResp.StatusCode, ovRaw)
	}
	if strings.Contains(ovRaw, privateSessCode) || strings.Contains(ovRaw, "Owner Private Vault") {
		t.Fatalf("SECURITY LEAK: partner GET /api/v3/ui/overview leaked private data: %s", ovRaw)
	}
	ovWin, _ := ovBody["window"].(map[string]any)
	ovSessions, _ := ovWin["sessions"].([]any)
	foundOvSess := false
	for _, rawS := range ovSessions {
		sObj, _ := rawS.(map[string]any)
		if sObj["code"] == sharedSessCode {
			foundOvSess = true
		}
	}
	if !foundOvSess {
		t.Fatalf("partner GET /api/v3/ui/overview missing shared session %s: %s", sharedSessCode, ovRaw)
	}
	ovThreads, _ := ovWin["threads"].([]any)
	foundOvThread := false
	for _, rawT := range ovThreads {
		tObj, _ := rawT.(map[string]any)
		if int64(tObj["id"].(float64)) == sharedThreadID {
			foundOvThread = true
		}
	}
	if !foundOvThread {
		t.Fatalf("partner GET /api/v3/ui/overview missing shared thread %d: %s", sharedThreadID, ovRaw)
	}

	// The owner sees the partner (no agent or machine of their own) as a human participant of
	// the shared thread, with presence, and as a teammate with presence.
	ownResp, ownBody, ownRaw := doJSON(http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, ownerHeaders)
	if ownResp.StatusCode != http.StatusOK {
		t.Fatalf("owner GET /api/v3/ui/overview status=%d body=%s", ownResp.StatusCode, ownRaw)
	}
	ownWin, _ := ownBody["window"].(map[string]any)
	ownThreads, _ := ownWin["threads"].([]any)
	var partnerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = $1`, partnerLogin).Scan(&partnerUserID); err != nil {
		t.Fatalf("query partner user id: %v", err)
	}
	linked := false
	for _, rawT := range ownThreads {
		tObj, _ := rawT.(map[string]any)
		if int64(tObj["id"].(float64)) != sharedThreadID {
			continue
		}
		hps, _ := tObj["human_participants"].([]any)
		for _, rawH := range hps {
			hp, _ := rawH.(map[string]any)
			if int64(hp["user_id"].(float64)) == partnerUserID {
				linked = true
				if hp["agent_type"] != "human" || hp["display_name"] != partnerDisplayName {
					t.Fatalf("human_participants entry = %v", hp)
				}
				if pres, _ := hp["presence"].(map[string]any); pres["state"] == nil {
					t.Fatalf("human_participants entry has no presence: %v", hp)
				}
			}
		}
	}
	if !linked {
		t.Fatalf("shared thread %d lacks partner in human_participants: %s", sharedThreadID, ownRaw)
	}
	ownTeams, _ := ownBody["teams"].([]any)
	foundMember := false
	for _, rawTeam := range ownTeams {
		team, _ := rawTeam.(map[string]any)
		members, _ := team["members"].([]any)
		for _, rawM := range members {
			m, _ := rawM.(map[string]any)
			if int64(m["user_id"].(float64)) == partnerUserID {
				foundMember = true
				if pres, _ := m["presence"].(map[string]any); pres["state"] == nil {
					t.Fatalf("team member has no presence: %v", m)
				}
				if lmAt, _ := m["last_message_at"].(string); lmAt == "" {
					t.Fatalf("team member missing last_message_at: %v", m)
				}
				if lmSince, ok := m["last_message_since_s"].(float64); !ok || lmSince < 0 {
					t.Fatalf("team member invalid last_message_since_s: %v", m)
				}
			}
		}
	}
	if !foundMember {
		t.Fatalf("partner missing from overview teams members: %s", ownRaw)
	}

	// --- A handoff of the owner's session: the partner learns who took over, no more ---
	insertHandoff := func(sessionID, agentID, ownerID int64, reason string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, handoff_note, reason, requested_at, done_at)
			VALUES ($1, $2, 'done', 'human', 'owner', $3, 'PRIVATE-NOTE', $4, $5, $5) RETURNING id
		`, sessionID, agentID, ownerID, reason, clk.Now().UTC()).Scan(&id); err != nil {
			t.Fatalf("insert handoff: %v", err)
		}
		return id
	}
	ownerHandoffID := insertHandoff(sharedSessID, sharedAgentID, ownerUserID, "PRIVATE-REASON")
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, 'system', 'handoff: PRIVATE-TEXT', 'invited', $3, $4)
	`, sharedThreadID, sharedTeamID, fmt.Sprintf(`{"by":"handoff","handoff_id":%d,"reason":"PRIVATE-REASON","requested_by":"human","changes":{"model":["PRIVATE-MODEL","y"]},"predecessor":"x","invited":"y"}`, ownerHandoffID), clk.Now().UTC()); err != nil {
		t.Fatalf("insert handoff line: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, origin_thread_id, depth, parameters)
		VALUES ('agora/host.session.spawn', $1, 'operator', 'owner', $2, 1, '{"instruction":"PRIVATE-INSTRUCTION"}')
	`, sharedSessID, sharedThreadID); err != nil {
		t.Fatalf("insert launch: %v", err)
	}
	messagesPath := fmt.Sprintf("/api/v3/threads/%d/messages", sharedThreadID)
	for _, path := range []string{messagesPath, fmt.Sprintf("/api/v3/ui/threads/%d/launch", sharedThreadID)} {
		resp, _, raw := doJSON(http.MethodGet, path, nil, partnerHeaders)
		if resp.StatusCode != http.StatusOK || strings.Contains(raw, "PRIVATE-") {
			t.Fatalf("partner GET %s: status=%d body=%s", path, resp.StatusCode, raw)
		}
	}
	if _, _, raw := doJSON(http.MethodGet, messagesPath, nil, partnerHeaders); !strings.Contains(raw, "handed over to") {
		t.Fatalf("the partner does not learn of the handoff: %s", raw)
	}
	if _, _, raw := doJSON(http.MethodGet, messagesPath, nil, ownerHeaders); !strings.Contains(raw, "PRIVATE-REASON") {
		t.Fatalf("the owner no longer reads why their session handed over: %s", raw)
	}

	// --- The platform administrator only gets their own handoffs ---
	var partnerMachineID, partnerAgentID, partnerSessID int64
	if err := pool.QueryRow(ctx, `UPDATE users SET platform_admin = TRUE WHERE id = $1 RETURNING id`, ownerUserID).Scan(&ownerUserID); err != nil {
		t.Fatalf("make the owner a platform administrator: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'partner-workstation', 'machine') RETURNING id
	`, partnerUserID).Scan(&partnerMachineID); err != nil {
		t.Fatalf("insert partner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude', 'partner-worker', 'repo') RETURNING id
	`, partnerMachineID).Scan(&partnerAgentID); err != nil {
		t.Fatalf("insert partner agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'ptr77', 'claude', 'push', $2, $2) RETURNING id
	`, partnerAgentID, clk.Now().UTC()).Scan(&partnerSessID); err != nil {
		t.Fatalf("insert partner session: %v", err)
	}
	partnerHandoffID := insertHandoff(partnerSessID, partnerAgentID, partnerUserID, "PARTNER-REASON")
	for _, path := range []string{"/api/v3/ui/handoffs?all=true", "/api/v3/ui/sessions/handoffs?all=true"} {
		resp, _, raw := doJSON(http.MethodGet, path, nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || strings.Contains(raw, "PARTNER-REASON") || !strings.Contains(raw, "PRIVATE-REASON") {
			t.Fatalf("administrator GET %s: status=%d body=%s", path, resp.StatusCode, raw)
		}
	}
	for path, body := range map[string]map[string]any{
		fmt.Sprintf("/api/v3/ui/sessions/%d/handoffs", partnerSessID):  {"reason": "x"},
		fmt.Sprintf("/api/v3/sessions/%d/handoff-note", partnerSessID): {"note": "x"},
	} {
		if resp, _, raw := doJSON(http.MethodPost, path, body, ownerHeaders); (resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound) || strings.Contains(raw, "no_handoff") {
			t.Fatalf("administrator POST %s: status=%d body=%s, want a refusal", path, resp.StatusCode, raw)
		}
	}
	seenPath := fmt.Sprintf("/api/v3/ui/handoffs/%d/seen", partnerHandoffID)
	if resp, _, raw := doJSON(http.MethodPost, seenPath, map[string]any{}, ownerHeaders); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("administrator POST %s: status=%d body=%s, want 404", seenPath, resp.StatusCode, raw)
	}
	if resp, _, raw := doJSON(http.MethodPost, seenPath, map[string]any{}, partnerHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("partner POST %s: status=%d body=%s, want 200", seenPath, resp.StatusCode, raw)
	}
}
