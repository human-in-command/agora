package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

type o2SpyEventBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *o2SpyEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *o2SpyEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

func (b *o2SpyEventBus) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

func (b *o2SpyEventBus) HasChannelEvent(channel, evType string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ev := range b.events {
		if ev.Channel == channel && ev.Type == evType {
			return true
		}
	}
	return false
}

// buildOversizedPNGHeader constructs a minimal valid PNG header (signature + IHDR)
// declaring width x height without allocating pixel data, so DecodeConfig sees the
// oversized dimensions without triggering an OOM during test setup.
func buildOversizedPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	// Standard 8-byte PNG signature.
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	// IHDR chunk: 13 bytes payload.
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type (RGB)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
	buf.Write(lenBuf[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])
	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdr[:])
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	buf.Write(crcBuf[:])
	return buf.Bytes()
}

func TestDefaultDeckChoicesCanonicalKeys(t *testing.T) {
	choices := domain.DefaultDeckChoices()
	if len(choices) != 3 {
		t.Fatalf("DefaultDeckChoices len = %d, want 3", len(choices))
	}
	want := []string{"kept", "to_redo", "discarded"}
	for i, w := range want {
		if choices[i].Key != w {
			t.Fatalf("choice[%d].Key = %q, want %q", i, choices[i].Key, w)
		}
	}
}

func TestOpusAuditO2Integration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &o2SpyEventBus{}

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

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		EventBus:      bus,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
		PasskeyRPID:   "localhost",
		PasskeyOrigin: "https://localhost",
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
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
			t.Fatalf("new request: %v", err)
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
		return resp, parsed
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// 1. Setup operator account via real HTTP setup endpoint.
	setupResp, setupJSON := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Audit Org",
		"personal_code":     "audit-secret-code-2026",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupJSON)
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
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("query owner user id: %v", err)
	}

	// 2. Enroll workstation machine and declare an agent session.
	enrResp, enrJSON := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation",
		"account": "operator",
		"kind":    "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%v", enrResp.StatusCode, enrJSON)
	}
	userCode := enrJSON["user_code"].(string)
	deviceCode := enrJSON["device_code"].(string)

	accResp, accJSON := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", nil, opHeaders)
	if accResp.StatusCode != http.StatusOK {
		t.Fatalf("approve enrollment status=%d body=%v", accResp.StatusCode, accJSON)
	}
	pollResp, pollJSON := doJSON(http.MethodPost, "/api/v3/enroll/token", map[string]any{
		"device_code": deviceCode,
	}, nil)
	if pollResp.StatusCode != http.StatusOK {
		t.Fatalf("poll enrollment token status=%d body=%v", pollResp.StatusCode, pollJSON)
	}
	machToken := pollJSON["token"].(string)

	var machID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE name = 'workstation'`).Scan(&machID); err != nil {
		t.Fatalf("query machine id: %v", err)
	}

	sessResp, sessJSON := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":       "worker",
		"agent_type": "claude-code",
		"repo":       "demo",
	}, map[string]string{"X-Agora-Token": machToken})
	if sessResp.StatusCode != http.StatusOK && sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session status=%d body=%v", sessResp.StatusCode, sessJSON)
	}
	sessCode := sessJSON["code"].(string)
	sessHeaders := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": sessCode,
	}

	// Create a personal thread as operator (adds operator@agora as human participant)
	// and invite the agent session.
	resp, thResp := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Audit verification thread",
		"participants": []string{"worker@workstation#" + sessCode},
	}, opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create thread status=%d body=%v", resp.StatusCode, thResp)
	}
	threadID := int64(thResp["id"].(float64))

	t.Run("full request decoding, persistence, and UI for-you rendering", func(t *testing.T) {
		resp, postBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "Which rollout strategy should we pick?",
			"summary": "Rollout strategy",
			"request": map[string]any{
				"question":    true,
				"options":     []string{"Canary", "Blue-green", "Immediate"},
				"recommended": 1,
				"confirm":     true,
			},
		}, sessHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("post question status=%d body=%v", resp.StatusCode, postBody)
		}
		msgMap := postBody["message"].(map[string]any)
		if msgMap["kind"] != "request" {
			t.Fatalf("kind = %v, want request", msgMap["kind"])
		}
		opts, ok := msgMap["options"].([]any)
		if !ok || len(opts) != 3 || opts[0] != "Canary" || opts[1] != "Blue-green" {
			t.Fatalf("message.options = %v, want 3 options", msgMap["options"])
		}
		if rec, ok := msgMap["recommended"].(float64); !ok || int(rec) != 1 {
			t.Fatalf("message.recommended = %v, want 1", msgMap["recommended"])
		}
		reqMap := msgMap["request"].(map[string]any)
		reqOpts, ok := reqMap["options"].([]any)
		if !ok || len(reqOpts) != 3 {
			t.Fatalf("message.request.options = %v, want 3 options", reqMap["options"])
		}
		statuses := reqMap["statuses"].([]any)
		if len(statuses) != 1 {
			t.Fatalf("auto-targeted human statuses len = %d, want 1", len(statuses))
		}

		// Verify GET /messages returns persisted options & recommended.
		listResp, listBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, opHeaders)
		if listResp.StatusCode != http.StatusOK {
			t.Fatalf("list messages status=%d body=%v", listResp.StatusCode, listBody)
		}
		items := listBody["items"].([]any)
		var foundMsg map[string]any
		for _, raw := range items {
			m := raw.(map[string]any)
			if m["kind"] == "request" {
				foundMsg = m
			}
		}
		if foundMsg == nil {
			t.Fatalf("request message not found in GET /messages")
		}
		if gotOpts, ok := foundMsg["options"].([]any); !ok || len(gotOpts) != 3 {
			t.Fatalf("GET /messages options = %v, want 3 options", foundMsg["options"])
		}
		if gotRec, ok := foundMsg["recommended"].(float64); !ok || int(gotRec) != 1 {
			t.Fatalf("GET /messages recommended = %v, want 1", foundMsg["recommended"])
		}

		// Verify GET /api/v3/ui/for-you surfaces the question with options & recommended.
		fyResp, fyBody := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, opHeaders)
		if fyResp.StatusCode != http.StatusOK {
			t.Fatalf("for-you status=%d body=%v", fyResp.StatusCode, fyBody)
		}
		questions := fyBody["questions"].([]any)
		if len(questions) == 0 {
			t.Fatalf("expected at least one question in for-you, got %v", fyBody)
		}
		q0 := questions[0].(map[string]any)
		if qOpts, ok := q0["options"].([]any); !ok || len(qOpts) != 3 {
			t.Fatalf("for-you question options = %v, want 3", q0["options"])
		}
		if qRec, ok := q0["recommended"].(float64); !ok || int(qRec) != 1 {
			t.Fatalf("for-you question recommended = %v, want 1", q0["recommended"])
		}

		// Verify team announcement persistence & rendering.
		var orgID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM organizations LIMIT 1`).Scan(&orgID); err != nil {
			t.Fatalf("query org: %v", err)
		}
		var teamID int64
		if err := pool.QueryRow(ctx, `INSERT INTO teams (organization_id, name, created_at) VALUES ($1, 'core-team', $2) RETURNING id`, orgID, now).Scan(&teamID); err != nil {
			t.Fatalf("insert team: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, teamID, ownerUserID); err != nil {
			t.Fatalf("insert team member: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			SELECT s.agent_id, $1, 'both', $2, $3, s.id
			FROM sessions s
			WHERE s.code = $4
		`, teamID, ownerUserID, now, sessCode); err != nil {
			t.Fatalf("insert team availability: %v", err)
		}
		teamThResp, teamThBody := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Team announcement thread",
			"team_id":      teamID,
			"participants": []string{"worker@workstation#" + sessCode},
		}, opHeaders)
		if teamThResp.StatusCode != http.StatusCreated {
			t.Fatalf("create team thread status=%d body=%v", teamThResp.StatusCode, teamThBody)
		}
		teamThreadID := int64(teamThBody["id"].(float64))
		annResp, annBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", teamThreadID), map[string]any{
			"content": "Who can pick up the release checklist?",
			"request": map[string]any{
				"announcement": true,
			},
		}, sessHeaders)
		if annResp.StatusCode != http.StatusCreated {
			t.Fatalf("post announcement status=%d body=%v", annResp.StatusCode, annBody)
		}
		annMsg := annBody["message"].(map[string]any)
		annReq := annMsg["request"].(map[string]any)
		if annReq["announcement"] == nil {
			t.Fatalf("expected request.announcement in POST response, got %v", annReq)
		}
		// Confirm GET /messages also returns request.announcement.
		teamMsgsResp, teamMsgsBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", teamThreadID), nil, opHeaders)
		if teamMsgsResp.StatusCode != http.StatusOK {
			t.Fatalf("list team messages status=%d", teamMsgsResp.StatusCode)
		}
		var sawAnnouncement bool
		for _, raw := range teamMsgsBody["items"].([]any) {
			m := raw.(map[string]any)
			if r, ok := m["request"].(map[string]any); ok && r["announcement"] != nil {
				sawAnnouncement = true
			}
		}
		if !sawAnnouncement {
			t.Fatalf("expected request.announcement in GET /messages, got %v", teamMsgsBody["items"])
		}
	})

	t.Run("a panel accepts both canonical English and legacy French verdicts", func(t *testing.T) {
		dkResp, dkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title": "Design options",
		}, sessHeaders)
		if dkResp.StatusCode != http.StatusCreated {
			t.Fatalf("create deck status=%d body=%v", dkResp.StatusCode, dkBody)
		}
		deckID := int64(dkBody["id"].(float64))

		blkResp, blkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":    "text",
			"content": "Option A proposal",
			"choices": []string{"Kept", "To redo*", "Discarded"},
		}, sessHeaders)
		if blkResp.StatusCode != http.StatusCreated {
			t.Fatalf("create block status=%d body=%v", blkResp.StatusCode, blkBody)
		}
		blockID := int64(blkBody["id"].(float64))

		// Canonical English verdict "kept" -> 200 OK.
		v1Resp, v1Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, blockID), map[string]any{
			"status": "kept",
		}, opHeaders)
		if v1Resp.StatusCode != http.StatusOK {
			t.Fatalf("verdict kept status=%d body=%v", v1Resp.StatusCode, v1Body)
		}

		// Legacy French verdict "retenu" -> 200 OK.
		v2Resp, v2Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, blockID), map[string]any{
			"status": "retenu",
		}, opHeaders)
		if v2Resp.StatusCode != http.StatusOK {
			t.Fatalf("verdict retenu status=%d body=%v", v2Resp.StatusCode, v2Body)
		}

		// Simulate a deck that predates per-panel choices, with French choice keys stored in JSON.
		if _, err := pool.Exec(ctx, `UPDATE blocks SET choices = NULL WHERE id = $1`, blockID); err != nil {
			t.Fatalf("make the block predate per-panel choices: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			UPDATE decks
			SET nature = 'decide', choice = '[{"key":"retenu","label":"Retained","resume":false},{"key":"a_refaire","label":"To redo","resume":true},{"key":"ecarte","label":"Discarded","resume":false}]'::jsonb
			WHERE id = $1
		`, deckID); err != nil {
			t.Fatalf("update legacy deck choices: %v", err)
		}
		v3Resp, v3Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, blockID), map[string]any{
			"status": "kept",
		}, opHeaders)
		if v3Resp.StatusCode != http.StatusOK {
			t.Fatalf("verdict kept on legacy French deck status=%d body=%v", v3Resp.StatusCode, v3Body)
		}
	})

	t.Run("content mutations publish machine and user EventBus wakeups", func(t *testing.T) {
		machChan := fmt.Sprintf("machine_%d", machID)
		userChan := fmt.Sprintf("user_%d", ownerUserID)

		// 1. Document deposit.
		bus.Reset()
		docResp, docBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), map[string]any{
			"title":   "Spec",
			"content": "# Initial spec",
		}, sessHeaders)
		if docResp.StatusCode != http.StatusCreated {
			t.Fatalf("deposit document status=%d body=%v", docResp.StatusCode, docBody)
		}
		if !bus.HasChannelEvent(machChan, "message_created") || !bus.HasChannelEvent(userChan, "message_created") {
			t.Fatalf("document deposit did not wake machine (%s) and user (%s)", machChan, userChan)
		}

		// 2. Attachment upload.
		bus.Reset()
		pngBytes, _ := base64.StdEncoding.DecodeString(samplePNGBase64)
		req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v3/threads/%d/attachments?name=note.png", srv.URL, threadID), bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatalf("new upload req: %v", err)
		}
		req.Header.Set("Content-Type", "image/png")
		req.Header.Set("Cookie", opCookie)
		req.Header.Set("X-Agora-Interface", "1")
		upResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("upload attachment: %v", err)
		}
		upResp.Body.Close()
		if upResp.StatusCode != http.StatusCreated {
			t.Fatalf("upload attachment status=%d", upResp.StatusCode)
		}
		if !bus.HasChannelEvent(machChan, "message_created") || !bus.HasChannelEvent(userChan, "message_created") {
			t.Fatalf("attachment upload did not wake machine (%s) and user (%s)", machChan, userChan)
		}

		// 3. Secret entrusted.
		if _, err := pool.Exec(ctx, `UPDATE sessions SET deliverer = 'connector' WHERE ended_at IS NULL`); err != nil {
			t.Fatalf("mark connector deliverer: %v", err)
		}
		bus.Reset()
		secResp, secBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID), map[string]any{
			"secret": "top-secret-token",
			"note":   "API key",
		}, opHeaders)
		if secResp.StatusCode != http.StatusCreated {
			t.Fatalf("entrust secret status=%d body=%v", secResp.StatusCode, secBody)
		}
		if !bus.HasChannelEvent(machChan, "message_created") || !bus.HasChannelEvent(userChan, "message_created") {
			t.Fatalf("secret entrust did not wake machine (%s) and user (%s)", machChan, userChan)
		}
	})

	t.Run("thread pagination with after on DESC list returns strictly older threads", func(t *testing.T) {
		var createdIDs []int64
		for i := 0; i < 4; i++ {
			clk.Advance(time.Minute)
			r, b := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
				"subject": fmt.Sprintf("Paginated thread %d", i+1),
			}, opHeaders)
			if r.StatusCode != http.StatusCreated {
				t.Fatalf("create paginated thread %d status=%d body=%v", i+1, r.StatusCode, b)
			}
			createdIDs = append(createdIDs, int64(b["id"].(float64)))
		}

		p1Resp, p1Body := doJSON(http.MethodGet, "/api/v3/threads?limit=2", nil, opHeaders)
		if p1Resp.StatusCode != http.StatusOK {
			t.Fatalf("page 1 status=%d body=%v", p1Resp.StatusCode, p1Body)
		}
		p1Items := p1Body["items"].([]any)
		if len(p1Items) != 2 {
			t.Fatalf("page 1 len = %d, want 2", len(p1Items))
		}
		cursor, _ := p1Body["next_cursor"].(string)
		if cursor == "" {
			t.Fatalf("expected non-empty next_cursor on page 1, got %v", p1Body)
		}
		p1ID0 := int64(p1Items[0].(map[string]any)["id"].(float64))
		p1ID1 := int64(p1Items[1].(map[string]any)["id"].(float64))
		if p1ID0 != createdIDs[3] || p1ID1 != createdIDs[2] {
			t.Fatalf("page 1 IDs = [%d, %d], want [%d, %d]", p1ID0, p1ID1, createdIDs[3], createdIDs[2])
		}

		p2Resp, p2Body := doJSON(http.MethodGet, "/api/v3/threads?limit=2&after="+cursor, nil, opHeaders)
		if p2Resp.StatusCode != http.StatusOK {
			t.Fatalf("page 2 status=%d body=%v", p2Resp.StatusCode, p2Body)
		}
		p2Items := p2Body["items"].([]any)
		if len(p2Items) != 2 {
			t.Fatalf("page 2 len = %d, want 2", len(p2Items))
		}
		p2ID0 := int64(p2Items[0].(map[string]any)["id"].(float64))
		p2ID1 := int64(p2Items[1].(map[string]any)["id"].(float64))
		if p2ID0 != createdIDs[1] || p2ID1 != createdIDs[0] {
			t.Fatalf("page 2 IDs = [%d, %d], want strictly older [%d, %d]", p2ID0, p2ID1, createdIDs[1], createdIDs[0])
		}
	})

	t.Run("extensionless PNG upload sniffs MIME type and thumbnail pixel cap rejects oversized image", func(t *testing.T) {
		// 1. Extensionless PNG uploaded with application/octet-stream -> sniffed as image/png.
		pngBytes, _ := base64.StdEncoding.DecodeString(samplePNGBase64)
		req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v3/threads/%d/attachments?name=capture", srv.URL, threadID), bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatalf("new sniff upload req: %v", err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Cookie", opCookie)
		req.Header.Set("X-Agora-Interface", "1")
		upResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("sniff upload: %v", err)
		}
		rawUp, _ := io.ReadAll(upResp.Body)
		upResp.Body.Close()
		if upResp.StatusCode != http.StatusCreated {
			t.Fatalf("sniff upload status=%d body=%s", upResp.StatusCode, string(rawUp))
		}
		var upBody map[string]any
		_ = json.Unmarshal(rawUp, &upBody)
		att := upBody["attachment"].(map[string]any)
		if att["content_type"] != "image/png" {
			t.Fatalf("sniffed content_type = %v, want image/png", att["content_type"])
		}

		// 2. Oversized 20000x20000 PNG header -> thumbnail rejected with 413 image_too_large before full decode.
		bigPNG := buildOversizedPNGHeader(20000, 20000)
		bigReq, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v3/threads/%d/attachments?name=huge.png", srv.URL, threadID), bytes.NewReader(bigPNG))
		if err != nil {
			t.Fatalf("new huge upload req: %v", err)
		}
		bigReq.Header.Set("Content-Type", "image/png")
		bigReq.Header.Set("Cookie", opCookie)
		bigReq.Header.Set("X-Agora-Interface", "1")
		bigUpResp, err := http.DefaultClient.Do(bigReq)
		if err != nil {
			t.Fatalf("huge upload: %v", err)
		}
		rawBig, _ := io.ReadAll(bigUpResp.Body)
		bigUpResp.Body.Close()
		if bigUpResp.StatusCode != http.StatusCreated {
			t.Fatalf("huge upload status=%d body=%s", bigUpResp.StatusCode, string(rawBig))
		}
		var bigUpBody map[string]any
		_ = json.Unmarshal(rawBig, &bigUpBody)
		bigAttID := int64(bigUpBody["attachment"].(map[string]any)["id"].(float64))

		thumbReq, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/v3/threads/%d/attachments/%d/thumbnail?size=m", srv.URL, threadID, bigAttID), nil)
		if err != nil {
			t.Fatalf("new thumb req: %v", err)
		}
		thumbReq.Header.Set("Cookie", opCookie)
		thumbReq.Header.Set("X-Agora-Interface", "1")
		thumbResp, err := http.DefaultClient.Do(thumbReq)
		if err != nil {
			t.Fatalf("thumb req: %v", err)
		}
		rawThumb, _ := io.ReadAll(thumbResp.Body)
		thumbResp.Body.Close()
		if thumbResp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized thumbnail status = %d, want 413 (body=%s)", thumbResp.StatusCode, string(rawThumb))
		}
	})
}
