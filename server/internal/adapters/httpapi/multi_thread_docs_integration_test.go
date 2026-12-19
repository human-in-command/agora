package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestMultiThreadDocumentsIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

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
		t.Fatalf("secret keys: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Logger:        logger,
		Clock:         clk,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
	})

	doRaw := func(method, target string, body []byte, contentType string, headers map[string]string) (int, []byte) {
		t.Helper()
		var bodyReader io.Reader
		if body != nil {
			bodyReader = bytes.NewReader(body)
		}
		req := httptest.NewRequest(method, target, bodyReader)
		req.RemoteAddr = "127.0.0.1:1234"
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}

	doJSON := func(method, target string, payload any, headers map[string]string) (int, map[string]any, string) {
		t.Helper()
		var raw []byte
		ct := ""
		if payload != nil {
			var err error
			raw, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			ct = "application/json"
		}
		code, respBytes := doRaw(method, target, raw, ct, headers)
		var parsed map[string]any
		_ = json.Unmarshal(respBytes, &parsed)
		return code, parsed, string(respBytes)
	}

	errorCode := func(body map[string]any) string {
		if c, ok := body["error"].(string); ok {
			return c
		}
		if errObj, ok := body["error"].(map[string]any); ok {
			if c, ok := errObj["code"].(string); ok {
				return c
			}
		}
		return ""
	}

	// Seed primary owner user + outsider user.
	var ownerUserID, outsiderUserID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('owner-one', 'Owner One', 'owner-one@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&ownerUserID); err != nil {
		t.Fatalf("seed owner user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('outsider-two', 'Outsider Two', 'outsider-two@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&outsiderUserID); err != nil {
		t.Fatalf("seed outsider user: %v", err)
	}

	ownerUITok := "tok-mt-owner-ui"
	outsiderUITok := "tok-mt-outsider-ui"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4), ($5, $6, $3, $4)
	`, app.SHA256Hex(ownerUITok), ownerUserID, now, now.Add(24*time.Hour),
		app.SHA256Hex(outsiderUITok), outsiderUserID); err != nil {
		t.Fatalf("seed ui sessions: %v", err)
	}
	ownerUIHdr := map[string]string{
		"Cookie":            "odea_interface=" + ownerUITok,
		"X-Agora-Interface": "1",
	}
	outsiderUIHdr := map[string]string{
		"Cookie":            "odea_interface=" + outsiderUITok,
		"X-Agora-Interface": "1",
	}

	// Seed machine + two agents (agentA, agentB) for ownerUser, and one outsider agent.
	ownerMachineTok := "tok-mt-owner-machine"
	outsiderMachineTok := "tok-mt-outsider-machine"
	var ownerMachineID, outsiderMachineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'owner-host', 'machine', FALSE, FALSE, $2) RETURNING id
	`, ownerUserID, now).Scan(&ownerMachineID); err != nil {
		t.Fatalf("seed owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'outsider-host', 'machine', FALSE, FALSE, $2) RETURNING id
	`, outsiderUserID, now).Scan(&outsiderMachineID); err != nil {
		t.Fatalf("seed outsider machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap'), ($4, $5, $3, 'bootstrap')
	`, ownerMachineID, app.SHA256Hex(ownerMachineTok), now,
		outsiderMachineID, app.SHA256Hex(outsiderMachineTok)); err != nil {
		t.Fatalf("seed machine tokens: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, measured_at)
		VALUES ($1, 'claude-code', $2), ($3, 'codex', $2)
	`, ownerMachineID, now, outsiderMachineID); err != nil {
		t.Fatalf("seed installations: %v", err)
	}

	var agentAID, agentBID, helperAgentID, outsiderAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'lead', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&agentAID); err != nil {
		t.Fatalf("seed agentA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'sub', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&agentBID); err != nil {
		t.Fatalf("seed agentB: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'helper', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&helperAgentID); err != nil {
		t.Fatalf("seed helper agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'codex', 'stranger', 'other', $2, $2) RETURNING id
	`, outsiderMachineID, now).Scan(&outsiderAgentID); err != nil {
		t.Fatalf("seed outsider agent: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES
		  ($1, 'lead1', 'Lead', 'cli', 'poll', $5, $5),
		  ($2, 'sub01', 'Sub-agent', 'cli', 'poll', $5, $5),
		  ($3, 'hlp01', 'Helper', 'cli', 'poll', $5, $5),
		  ($4, 'ext01', 'Outsider', 'cli', 'poll', $5, $5)
	`, agentAID, agentBID, helperAgentID, outsiderAgentID, now); err != nil {
		t.Fatalf("seed sessions: %v", err)
	}

	leadHdr := map[string]string{
		"X-Agora-Token":   ownerMachineTok,
		"X-Agora-Session": "lead1",
	}
	subHdr := map[string]string{
		"X-Agora-Token":   ownerMachineTok,
		"X-Agora-Session": "sub01",
	}
	outsiderHdr := map[string]string{
		"X-Agora-Token":   outsiderMachineTok,
		"X-Agora-Session": "ext01",
	}

	// -------------------------------------------------------------------------
	// 1. Free origin thread: attach via thread creation, block attachment access,
	//    re-share B -> C, visibility isolation, revocation by origin, self-detach.
	// -------------------------------------------------------------------------
	code, thABody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Origin Free Thread A",
		"access":       "free",
		"participants": []string{"helper@owner-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create thread A: status=%d body=%s", code, raw)
	}
	threadAID := int64(thABody["id"].(float64))

	// Create a deck in thread A with a text block and an attachment block,
	// plus an unrelated attachment in thread A.
	code, deckABody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
		"title":    "Architecture Spec",
		"nature":   "read",
		"audience": "human",
		"state":    "ready",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create deck A: status=%d body=%s", code, raw)
	}
	deckAID := int64(deckABody["id"].(float64))

	code, blkBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckAID), map[string]any{
		"type":    "text",
		"content": "Initial architecture body.",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("add text block: status=%d body=%s", code, raw)
	}
	blockAID := int64(blkBody["id"].(float64))

	// Upload two attachments in thread A: one placed into deck A, one unrelated.
	code, upDeckAttBytes := doRaw(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments?name=diagram.txt", threadAID), []byte("diagram payload"), "text/plain", leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("upload deck attachment: status=%d body=%s", code, string(upDeckAttBytes))
	}
	var upDeckAtt map[string]any
	_ = json.Unmarshal(upDeckAttBytes, &upDeckAtt)
	deckAttID := int64(upDeckAtt["attachment"].(map[string]any)["id"].(float64))

	code, upUnrelAttBytes := doRaw(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments?name=private-note.txt", threadAID), []byte("private note"), "text/plain", leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("upload unrelated attachment: status=%d body=%s", code, string(upUnrelAttBytes))
	}
	var upUnrelAtt map[string]any
	_ = json.Unmarshal(upUnrelAttBytes, &upUnrelAtt)
	unrelAttID := int64(upUnrelAtt["attachment"].(map[string]any)["id"].(float64))

	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckAID), map[string]any{
		"type":       "attachment",
		"attachment": deckAttID,
		"caption":    "Shared diagram",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("add attachment block: status=%d body=%s", code, raw)
	}

	// Create thread B with doc_ids=[deckAID] and invite helper; sub-agent joins B next.
	code, thBBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Sub-agent Thread B",
		"access":       "free",
		"participants": []string{"helper@owner-host"},
		"doc_ids":      []int64{deckAID},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create thread B with doc_ids: status=%d body=%s", code, raw)
	}
	threadBID := int64(thBBody["id"].(float64))

	// Join thread B as sub-agent B (sub-agent B is NOT in thread A).
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/join", threadBID), map[string]any{"reason": "reading the documents of thread B"}, subHdr)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("sub join thread B: status=%d body=%s", code, raw)
	}

	// Sub-agent B reads deck A via thread B and downloads the deck's block attachment.
	code, readBBody, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadBID, deckAID), nil, subHdr)
	if code != http.StatusOK {
		t.Fatalf("sub read attached deck in B: status=%d body=%s", code, raw)
	}
	if int64(readBBody["origin_thread_id"].(float64)) != threadAID || readBBody["is_origin"].(bool) {
		t.Fatalf("unexpected origin metadata in B: %s", raw)
	}
	code, dlBytes := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadBID, deckAttID), nil, "", subHdr)
	if code != http.StatusOK || string(dlBytes) != "diagram payload" {
		t.Fatalf("download block attachment via B: status=%d body=%q", code, string(dlBytes))
	}
	// Unrelated attachment from thread A must NOT be accessible via thread B.
	code, _ = doRaw(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadBID, unrelAttID), nil, "", subHdr)
	if code != http.StatusNotFound {
		t.Fatalf("unrelated attachment via B: got status=%d, want 404", code)
	}

	// Sub-agent B creates thread C and re-shares deck A from B to C (allowed on free origin).
	code, thCBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Re-shared Thread C",
		"access":       "free",
		"participants": []string{"helper@owner-host"},
	}, subHdr)
	if code != http.StatusCreated {
		t.Fatalf("create thread C: status=%d body=%s", code, raw)
	}
	threadCID := int64(thCBody["id"].(float64))

	code, attachCBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadCID, deckAID), map[string]any{}, subHdr)
	if code != http.StatusCreated {
		t.Fatalf("re-share deck A to C: status=%d body=%s", code, raw)
	}
	if int64(attachCBody["origin_thread_id"].(float64)) != threadAID {
		t.Fatalf("attach C origin mismatch: %s", raw)
	}

	// Origin thread A sees BOTH B and C in /threads.
	code, listOriginThreads, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads", threadAID, deckAID), nil, leadHdr)
	if code != http.StatusOK {
		t.Fatalf("list deck threads from origin: status=%d body=%s", code, raw)
	}
	if int(listOriginThreads["attached_count"].(float64)) != 2 {
		t.Fatalf("origin expected attached_count=2, got %s", raw)
	}

	// Attached thread B only sees itself (+ origin), NOT sibling C.
	code, listBThreads, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads", threadBID, deckAID), nil, subHdr)
	if code != http.StatusOK {
		t.Fatalf("list deck threads from B: status=%d body=%s", code, raw)
	}
	if int(listBThreads["attached_count"].(float64)) != 1 {
		t.Fatalf("attached thread B must only see itself (attached_count=1), got %s", raw)
	}

	// UI Documents inbox deduplication: returns 1 row for deckAID with attached_count=2.
	code, uiDocsBody, raw := doJSON(http.MethodGet, "/api/v3/ui/documents?view=all", nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("ui documents list: status=%d body=%s", code, raw)
	}
	matches := 0
	for _, rawItem := range uiDocsBody["items"].([]any) {
		it := rawItem.(map[string]any)
		if int64(it["id"].(float64)) == deckAID {
			matches++
			if int(it["attached_count"].(float64)) != 2 {
				t.Fatalf("ui documents deckAID attached_count=%v, want 2", it["attached_count"])
			}
		}
	}
	if matches != 1 {
		t.Fatalf("ui documents expected exactly 1 deduplicated row for deckAID, got %d (%s)", matches, raw)
	}

	// Per-thread pin: pinning in B does not pin origin A.
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/pin", threadBID, deckAID), nil, subHdr)
	if code != http.StatusOK {
		t.Fatalf("pin in B: status=%d body=%s", code, raw)
	}
	code, deckInB, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadBID, deckAID), nil, subHdr)
	if code != http.StatusOK || !deckInB["pinned"].(bool) {
		t.Fatalf("expected pinned=true in B: status=%d body=%s", code, raw)
	}
	code, deckInA, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, deckAID), nil, leadHdr)
	if code != http.StatusOK || deckInA["pinned"].(bool) {
		t.Fatalf("expected pinned=false in origin A: status=%d body=%s", code, raw)
	}

	// Archiving from attached thread B returns 409 cannot_archive_attached.
	code, archErrBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/archive", threadBID, deckAID), map[string]any{}, subHdr)
	if code != http.StatusConflict || errorCode(archErrBody) != "cannot_archive_attached" {
		t.Fatalf("archive from attached thread B: status=%d code=%s body=%s", code, errorCode(archErrBody), raw)
	}

	// Detaching origin thread A returns 409 cannot_detach_origin.
	code, detOriginBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/detach", threadAID, deckAID), map[string]any{}, leadHdr)
	if code != http.StatusConflict || errorCode(detOriginBody) != "cannot_detach_origin" {
		t.Fatalf("detach origin thread A: status=%d code=%s body=%s", code, errorCode(detOriginBody), raw)
	}

	// Origin participant (lead) revokes C; sub-agent B detaches itself from B.
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/detach", threadAID, deckAID), map[string]any{
		"target_thread_id": threadCID,
	}, leadHdr)
	if code != http.StatusOK {
		t.Fatalf("origin revoke C: status=%d body=%s", code, raw)
	}
	code, _, _ = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadCID, deckAID), nil, subHdr)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 in C after revoke, got %d", code)
	}
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/detach", threadBID, deckAID), map[string]any{}, subHdr)
	if code != http.StatusOK {
		t.Fatalf("self-detach B: status=%d body=%s", code, raw)
	}

	// -------------------------------------------------------------------------
	// 2. Closed origin thread (access=invitation): creator/human only, no re-share.
	// -------------------------------------------------------------------------
	code, closedThBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Closed Origin Thread",
		"access":       "invitation",
		"participants": []string{"sub@owner-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create closed origin thread: status=%d body=%s", code, raw)
	}
	closedOriginID := int64(closedThBody["id"].(float64))

	code, closedDeckBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", closedOriginID), map[string]any{
		"title":  "Confidential Spec",
		"nature": "read",
		"state":  "ready",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create closed deck: status=%d body=%s", code, raw)
	}
	closedDeckID := int64(closedDeckBody["id"].(float64))

	// Non-creator participant (sub) cannot attach closedDeckID to B.
	code, closedRefBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadBID, closedDeckID), map[string]any{}, subHdr)
	if code != http.StatusForbidden || errorCode(closedRefBody) != "closed_origin_attach_forbidden" {
		t.Fatalf("non-creator attach closed origin: status=%d code=%s body=%s", code, errorCode(closedRefBody), raw)
	}

	// Creator (lead) attaches closedDeckID to B (with readonly=true).
	code, attachROBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadBID, closedDeckID), map[string]any{
		"readonly": true,
	}, leadHdr)
	if code != http.StatusCreated || attachROBody["effective_access_mode"] != "read" {
		t.Fatalf("creator attach closed deck readonly: status=%d body=%s", code, raw)
	}

	// Sub-agent B cannot re-share closedDeckID to C.
	code, reshareRefBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadCID, closedDeckID), map[string]any{}, subHdr)
	if code != http.StatusForbidden || errorCode(reshareRefBody) != "closed_origin_attach_forbidden" {
		t.Fatalf("re-share closed origin: status=%d code=%s body=%s", code, errorCode(reshareRefBody), raw)
	}

	// Read-only enforcement on closedDeckID in B: adding a block is refused with deck_readonly.
	code, roErrBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadBID, closedDeckID), map[string]any{
		"type":    "text",
		"content": "Should be blocked",
	}, subHdr)
	if code != http.StatusForbidden || errorCode(roErrBody) != "deck_readonly" {
		t.Fatalf("edit readonly deck in B: status=%d code=%s body=%s", code, errorCode(roErrBody), raw)
	}

	// Human owner CAN attach closedDeckID to C.
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/attach", threadCID, closedDeckID), map[string]any{}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("human operator attach closed deck to C: status=%d body=%s", code, raw)
	}

	// -------------------------------------------------------------------------
	// 3. Guest gateway one-way valve (outbound & inbound) + legacy document ID
	// -------------------------------------------------------------------------
	code, gwThBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "External Partner Thread",
		"access":       "free",
		"participants": []string{"helper@owner-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create guest thread: status=%d body=%s", code, raw)
	}
	guestThreadID := int64(gwThBody["id"].(float64))

	// Create and activate a guest gateway on guestThreadID.
	code, gwCreateBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways", guestThreadID), map[string]any{
		"name":        "Partner Guest",
		"permissions": "read_write",
		"duration_h":  24,
		"history":     false,
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("create gateway: status=%d body=%s", code, raw)
	}
	gwCode := gwCreateBody["code"].(string)
	code, gwActBody, raw := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": gwCode}, nil)
	if code != http.StatusOK {
		t.Fatalf("activate gateway: status=%d body=%s", code, raw)
	}
	gwHdr := map[string]string{"X-Agora-Passerelle": gwActBody["token"].(string)}

	clk.Advance(1 * time.Minute)

	// Deposit a document in guestThreadID (has both legacy documents.id and backing decks.id).
	code, guestDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", guestThreadID), map[string]any{
		"title":    "Shared Partner Brief",
		"content":  "Visible to partner and internal team.",
		"audience": "human",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("deposit doc in guest thread: status=%d body=%s", code, raw)
	}
	guestLegacyDocID := int64(guestDocBody["id"].(float64))

	// Outbound: internal participant attaches guest doc (by legacy documents.id!) from guestThreadID to internal thread B.
	code, outAttachBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", guestThreadID, guestLegacyDocID), map[string]any{
		"target_thread_id": threadBID,
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("outbound attach from guest origin by legacy doc ID: status=%d body=%s", code, raw)
	}
	guestDeckID := int64(outAttachBody["deck_id"].(float64))
	if outAttachBody["effective_access_mode"] != "read" {
		t.Fatalf("outbound from guest origin must be effective read-only, got %s", raw)
	}

	// Sub-agent in thread B reads guestDeckID (via legacy ID too), posts internal remark,
	// and is refused direct edits with origin_has_guest.
	code, guestDeckInB, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadBID, guestLegacyDocID), nil, subHdr)
	if code != http.StatusOK {
		t.Fatalf("read guest deck in B via legacy doc ID: status=%d body=%s", code, raw)
	}
	guestBlocks := guestDeckInB["blocks"].([]any)
	guestBlockID := int64(guestBlocks[0].(map[string]any)["id"].(float64))

	const internalSecretRemark = "INTERNAL-ONLY-REMARK-NEVER-FOR-GUEST"
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadBID, guestBlockID), map[string]any{
		"body": internalSecretRemark,
	}, subHdr)
	if code != http.StatusCreated {
		t.Fatalf("post internal remark on guest-origin deck: status=%d body=%s", code, raw)
	}

	code, patchErrBody, raw := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadBID, guestBlockID), map[string]any{
		"content": "Trying to edit guest doc directly from internal thread",
	}, subHdr)
	if code != http.StatusForbidden || errorCode(patchErrBody) != "origin_has_guest" {
		t.Fatalf("direct edit of guest-origin deck from B: status=%d code=%s body=%s", code, errorCode(patchErrBody), raw)
	}

	// Inbound: agent CANNOT attach internal deckAID into guestThreadID -> 403 guest_thread_human_only.
	code, inboundAgentErr, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", guestThreadID, deckAID), map[string]any{}, leadHdr)
	if code != http.StatusForbidden || errorCode(inboundAgentErr) != "guest_thread_human_only" {
		t.Fatalf("agent inbound attach to guest thread: status=%d code=%s body=%s", code, errorCode(inboundAgentErr), raw)
	}

	// Post an internal remark on deckAID in thread A BEFORE the human attaches it to guestThreadID.
	const internalDeckARemark = "INTERNAL-DECK-A-REMARK-LEAK-CHECK"
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadAID, blockAID), map[string]any{
		"body": internalDeckARemark,
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("post internal remark on deck A: status=%d body=%s", code, raw)
	}

	// Human owner attaches deckAID into guestThreadID -> 201 Created.
	clk.Advance(1 * time.Minute)
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/attach", guestThreadID, deckAID), map[string]any{}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("human inbound attach to guest thread: status=%d body=%s", code, raw)
	}

	// Explicit gateway view verification:
	// - Guest sees both guestLegacyDocID and deckAID in /api/v3/gateway/thread.
	// - Guest NEVER sees attach/detach system messages.
	// - Guest NEVER sees internal remarks, origin_thread_id, or attached_threads.
	code, gwThreadView, gwThreadRaw := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /gateway/thread: status=%d body=%s", code, gwThreadRaw)
	}
	if strings.Contains(gwThreadRaw, "attached document") || strings.Contains(gwThreadRaw, "detached document") ||
		strings.Contains(gwThreadRaw, internalSecretRemark) || strings.Contains(gwThreadRaw, internalDeckARemark) ||
		strings.Contains(gwThreadRaw, "origin_thread_id") || strings.Contains(gwThreadRaw, "attached_threads") {
		t.Fatalf("gateway thread view leaked internal info: %s", gwThreadRaw)
	}
	// A deck without a documents row and a row of the guest thread are numbered by
	// two sequences: when they share a number, the guest reads the deck under the
	// shifted one.
	deckANumber := domain.GuestDeckNumber(deckAID, deckAID == guestLegacyDocID)
	foundDeckAInGW := false
	for _, rawDoc := range gwThreadView["documents"].([]any) {
		dm := rawDoc.(map[string]any)
		if int64(dm["id"].(float64)) == deckANumber {
			foundDeckAInGW = true
		}
	}
	if !foundDeckAInGW {
		t.Fatalf("expected human-shared deckAID (%d) in gateway documents list: %s", deckAID, gwThreadRaw)
	}

	// Guest reads both documents directly via /api/v3/gateway/documents/{id}.
	for _, id := range []int64{guestLegacyDocID, deckANumber} {
		code, _, docRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/gateway/documents/%d", id), nil, gwHdr)
		if code != http.StatusOK {
			t.Fatalf("GET /gateway/documents/%d: status=%d body=%s", id, code, docRaw)
		}
		if strings.Contains(docRaw, internalSecretRemark) || strings.Contains(docRaw, internalDeckARemark) ||
			strings.Contains(docRaw, "origin_thread_id") || strings.Contains(docRaw, "attached_threads") {
			t.Fatalf("gateway document %d leaked internal info: %s", id, docRaw)
		}
	}

	// Guest token cannot call internal attach endpoint.
	code, _, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadBID, guestDeckID), map[string]any{}, gwHdr)
	if code != http.StatusUnauthorized && code != http.StatusForbidden {
		t.Fatalf("guest attach attempt expected 401/403, got %d", code)
	}

	// -------------------------------------------------------------------------
	// 4. LaunchSession with doc_ids attaches deck and includes hint in action
	// -------------------------------------------------------------------------
	code, launchBody, raw := doJSON(http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine":      "owner-host",
		"tool":         "claude-code",
		"because":      "test",
		"role":         "reviewer",
		"repo":         "agora",
		"cwd":          "/tmp/agora",
		"new_thread":   map[string]any{"subject": "Spawned Worker Thread"},
		"brief":        "Review the attached architecture spec.",
		"doc_ids":      []int64{deckAID},
		"doc_readonly": true,
	}, leadHdr)
	if code != http.StatusCreated && code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("launch session with doc_ids: status=%d body=%s", code, raw)
	}
	attachedDocsRaw, ok := launchBody["attached_docs"].([]any)
	if !ok || len(attachedDocsRaw) != 1 {
		t.Fatalf("expected 1 attached_doc in launch response, got %s", raw)
	}
	// Verify connector action payload includes the attached doc hint in instruction.
	code, actionsBody, raw := doJSON(http.MethodGet, "/api/v3/connector/actions", nil, map[string]string{
		"X-Agora-Token": ownerMachineTok,
	})
	if code != http.StatusOK {
		t.Fatalf("list connector actions: status=%d body=%s", code, raw)
	}
	if !strings.Contains(raw, "Architecture Spec") || !strings.Contains(raw, "read-only") {
		t.Fatalf("expected connector launch instruction to mention attached doc and read-only, got %s", raw)
	}
	_ = actionsBody

	// -------------------------------------------------------------------------
	// 5. Scope read-access alignment: out-of-scope threads return 404, not 403
	// -------------------------------------------------------------------------
	for _, tc := range []struct {
		name   string
		method string
		path   string
		hdr    map[string]string
	}{
		{"outsider session list decks", http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), outsiderHdr},
		{"outsider session get deck", http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, deckAID), outsiderHdr},
		{"outsider session move block", http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, blockAID), outsiderHdr},
		{"outsider operator list decks", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks", threadAID), outsiderUIHdr},
		{"outsider operator get deck", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d", threadAID, deckAID), outsiderUIHdr},
	} {
		code, _, raw := doJSON(tc.method, tc.path, map[string]any{}, tc.hdr)
		if code != http.StatusNotFound {
			t.Fatalf("%s: status=%d body=%s, want 404", tc.name, code, raw)
		}
	}

	// -------------------------------------------------------------------------
	// 6. Feedback scope alignment: sending feedback from a gateway thread
	//    includes only remarks authored in that thread.
	// -------------------------------------------------------------------------
	const humanInternalRemark = "HUMAN-INTERNAL-REMARK-THREAD-A-ONLY"
	const humanGuestRemark = "HUMAN-GUEST-REMARK-THREAD-G-ONLY"
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", threadAID, blockAID), map[string]any{
		"body": humanInternalRemark,
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("human remark in thread A: status=%d body=%s", code, raw)
	}
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", guestThreadID, blockAID), map[string]any{
		"body": humanGuestRemark,
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("human remark in guest thread: status=%d body=%s", code, raw)
	}
	clk.Advance(1 * time.Minute)
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/feedback", guestThreadID, deckAID), map[string]any{
		"action": "send",
	}, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("send feedback in guest thread: status=%d body=%s", code, raw)
	}
	code, _, gwAfterFeedbackRaw := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /gateway/thread after feedback: status=%d body=%s", code, gwAfterFeedbackRaw)
	}
	// The guest reads none of it: the human writes these remarks for their agents.
	if strings.Contains(gwAfterFeedbackRaw, humanGuestRemark) || strings.Contains(gwAfterFeedbackRaw, humanInternalRemark) {
		t.Fatalf("the guest reads the human's remarks: %s", gwAfterFeedbackRaw)
	}
	var feedback string
	if err := pool.QueryRow(ctx, `SELECT string_agg(content, E'\n') FROM messages WHERE thread_id = $1`, guestThreadID).Scan(&feedback); err != nil {
		t.Fatalf("query guest thread lines: %v", err)
	}
	if !strings.Contains(feedback, humanGuestRemark) || strings.Contains(feedback, humanInternalRemark) {
		t.Fatalf("the feedback must hold the remark of its own thread only: %s", feedback)
	}
	var deckAState string
	if err := pool.QueryRow(ctx, `SELECT state FROM decks WHERE id = $1`, deckAID).Scan(&deckAState); err != nil {
		t.Fatalf("query deckA state: %v", err)
	}
	if deckAState == "reviewed" {
		t.Fatalf("attached-thread feedback must not overwrite origin deck state to reviewed")
	}

	// -------------------------------------------------------------------------
	// 7. Re-attaching keeps existing access_mode; mode changes require an origin
	//    editor (or human) via PATCH .../threads/{target_thread_id} with system line.
	// -------------------------------------------------------------------------
	code, attachRODeckA, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadBID, deckAID), map[string]any{
		"readonly": true,
	}, leadHdr)
	if code != http.StatusCreated || attachRODeckA["access_mode"] != "read" {
		t.Fatalf("attach deckA readonly to B: status=%d body=%s", code, raw)
	}
	// Re-attaching from B with access_mode=edit preserves existing read-only mode.
	code, reattachDeckA, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadBID, deckAID), map[string]any{
		"access_mode": "edit",
	}, subHdr)
	if code != http.StatusOK || reattachDeckA["already"] != true || reattachDeckA["access_mode"] != "read" || reattachDeckA["effective_access_mode"] != "read" {
		t.Fatalf("re-attach must preserve access_mode=read: status=%d body=%s", code, raw)
	}
	// Sub-agent in read-only thread B still cannot edit or change access_mode.
	code, roBlkErr, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadBID, deckAID), map[string]any{
		"type":    "text",
		"content": "Should stay blocked after re-attach",
	}, subHdr)
	if code != http.StatusForbidden || errorCode(roBlkErr) != "deck_readonly" {
		t.Fatalf("expected 403 deck_readonly after re-attach: status=%d code=%s body=%s", code, errorCode(roBlkErr), raw)
	}
	code, modeRefErr, raw := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads/%d", threadBID, deckAID, threadBID), map[string]any{
		"access_mode": "edit",
	}, subHdr)
	if code != http.StatusForbidden {
		t.Fatalf("attached-only participant must not change access_mode: status=%d code=%s body=%s", code, errorCode(modeRefErr), raw)
	}
	// Done from a read-only attached thread is refused.
	code, doneROErr, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/archive", threadBID, deckAID), map[string]any{
		"done": true,
	}, ownerUIHdr)
	if code != http.StatusForbidden || errorCode(doneROErr) != "deck_readonly" {
		t.Fatalf("done on readonly attached thread: status=%d code=%s body=%s", code, errorCode(doneROErr), raw)
	}
	// Origin editor (lead) upgrades B's attachment to edit -> 200 + system message.
	code, modeOKBody, raw := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads/%d", threadAID, deckAID, threadBID), map[string]any{
		"access_mode": "edit",
	}, leadHdr)
	if code != http.StatusOK || modeOKBody["changed"] != true || modeOKBody["access_mode"] != "edit" || int64(modeOKBody["message_id"].(float64)) <= 0 {
		t.Fatalf("origin editor change access_mode to edit: status=%d body=%s", code, raw)
	}
	// Sub-agent in B can now add a block.
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadBID, deckAID), map[string]any{
		"type":    "text",
		"content": "Editable after origin upgrade.",
	}, subHdr)
	if code != http.StatusCreated {
		t.Fatalf("add block in B after mode upgrade: status=%d body=%s", code, raw)
	}

	// -------------------------------------------------------------------------
	// 8. ReplaceDocumentVersion enforces per-thread edit rules and keeps
	//    documents and blocks synchronized; permanent erase notifies attached threads.
	// -------------------------------------------------------------------------
	// Guest-origin document attached to B cannot be replaced via POST /documents/{id}/version.
	code, putGuestErr, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadBID, guestLegacyDocID), map[string]any{
		"content": "Attempted replace on guest-origin document",
	}, subHdr)
	if code != http.StatusForbidden || errorCode(putGuestErr) != "origin_has_guest" {
		t.Fatalf("replace guest-origin doc from B: status=%d code=%s body=%s", code, errorCode(putGuestErr), raw)
	}

	// Deposit a legacy document in thread A, attach read-only to B, verify refusal,
	// upgrade to edit, replace from B, verify documents + blocks stay in sync.
	code, syncDocBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadAID), map[string]any{
		"title":   "Sync Spec",
		"content": "Original body v1",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("deposit sync doc: status=%d body=%s", code, raw)
	}
	syncDocID := int64(syncDocBody["id"].(float64))
	code, syncAttachBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", threadAID, syncDocID), map[string]any{
		"target_thread_id": threadBID,
		"readonly":         true,
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach sync doc readonly to B: status=%d body=%s", code, raw)
	}
	syncDeckID := int64(syncAttachBody["deck_id"].(float64))

	code, putROErr, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadBID, syncDocID), map[string]any{
		"content": "Should be blocked while read-only",
	}, subHdr)
	if code != http.StatusForbidden || errorCode(putROErr) != "deck_readonly" {
		t.Fatalf("replace readonly doc from B: status=%d code=%s body=%s", code, errorCode(putROErr), raw)
	}
	code, _, raw = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads/%d", threadAID, syncDeckID, threadBID), map[string]any{
		"access_mode": "edit",
	}, leadHdr)
	if code != http.StatusOK {
		t.Fatalf("upgrade sync doc in B to edit: status=%d body=%s", code, raw)
	}
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadBID, syncDocID), map[string]any{
		"title":   "Sync Spec v2",
		"content": "Updated body v2 from B",
	}, subHdr)
	if code != http.StatusOK {
		t.Fatalf("replace editable doc from B: status=%d body=%s", code, raw)
	}
	code, docInA, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadAID, syncDocID), nil, leadHdr)
	if code != http.StatusOK || docInA["title"] != "Sync Spec v2" || docInA["content"] != "Updated body v2 from B" {
		t.Fatalf("documents table out of sync after replace from B: status=%d body=%s", code, raw)
	}
	code, deckSyncInA, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, syncDeckID), nil, leadHdr)
	if code != http.StatusOK || deckSyncInA["title"] != "Sync Spec v2" || !strings.Contains(raw, "Updated body v2 from B") {
		t.Fatalf("backing deck out of sync after replace from B: status=%d body=%s", code, raw)
	}

	// Permanent erase from origin A posts a system line in attached thread B.
	var ownerHumanAgentID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id ASC LIMIT 1`, ownerUserID).Scan(&ownerHumanAgentID); err != nil {
		t.Fatalf("lookup owner human agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
		VALUES ($1, $2, 'member', $3, 0) ON CONFLICT DO NOTHING
	`, threadAID, ownerHumanAgentID, now); err != nil {
		t.Fatalf("add human participant for erase: %v", err)
	}
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/erase", threadAID, syncDocID), map[string]any{
		"reason": "test cleanup",
	}, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("erase sync doc from origin A: status=%d body=%s", code, raw)
	}
	var eraseNoticeCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'document'
		  AND event_data->>'action' = 'detach' AND (event_data->>'deleted')::boolean = TRUE
	`, threadBID).Scan(&eraseNoticeCount); err != nil || eraseNoticeCount == 0 {
		t.Fatalf("expected erase notice system message in attached thread B, count=%d err=%v", eraseNoticeCount, err)
	}

	// -------------------------------------------------------------------------
	// 9. Private team thread visibility: non-participating team member does not
	//    see private thread ID/subject or remarks across deck endpoints.
	// -------------------------------------------------------------------------
	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('MultiThread Org', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'owner', $4), ($1, $3, 'member', $4)
	`, orgID, ownerUserID, outsiderUserID, now); err != nil {
		t.Fatalf("seed memberships: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Eng Team', TRUE, $2) RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $2, $4), ($1, $3, $4)
	`, teamID, ownerUserID, outsiderUserID, now); err != nil {
		t.Fatalf("seed team_members: %v", err)
	}

	var teamPublicID, teamPrivateID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, team_id, team_visibility, access, created_by, created_at, last_activity_at)
		VALUES ('Team Public Roadmap', 'open', 'team', $1, 'team', 'free', $2, $3, $3) RETURNING id
	`, teamID, ownerHumanAgentID, now).Scan(&teamPublicID); err != nil {
		t.Fatalf("seed team public thread: %v", err)
	}
	const privateTeamSubject = "PRIVATE-TEAM-SUBJECT-HIDDEN"
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, team_id, team_visibility, access, created_by, created_at, last_activity_at)
		VALUES ($1, 'open', 'team', $2, 'participants', 'invitation', $3, $4, $4) RETURNING id
	`, privateTeamSubject, teamID, ownerHumanAgentID, now).Scan(&teamPrivateID); err != nil {
		t.Fatalf("seed team private thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
		VALUES ($1, $3, 'creator', $4, 0), ($2, $3, 'creator', $4, 0) ON CONFLICT DO NOTHING
	`, teamPublicID, teamPrivateID, ownerHumanAgentID, now); err != nil {
		t.Fatalf("seed team thread participants: %v", err)
	}

	// Create a team deck in teamPublicID and attach it to teamPrivateID.
	code, teamDeckBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", teamPublicID), map[string]any{
		"title":  "Team Shared Plan",
		"nature": "read",
		"state":  "ready",
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("create team deck: status=%d body=%s", code, raw)
	}
	teamDeckID := int64(teamDeckBody["id"].(float64))
	code, teamBlkBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", teamPublicID, teamDeckID), map[string]any{
		"type":    "text",
		"content": "Shared team milestone content.",
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("add team deck block: status=%d body=%s", code, raw)
	}
	teamBlockID := int64(teamBlkBody["id"].(float64))
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/attach", teamPrivateID, teamDeckID), map[string]any{}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach team deck to private team thread: status=%d body=%s", code, raw)
	}

	const publicTeamRemark = "PUBLIC-TEAM-REMARK-VISIBLE"
	const privateTeamRemark = "PRIVATE-TEAM-REMARK-HIDDEN"
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", teamPublicID, teamBlockID), map[string]any{
		"body": publicTeamRemark,
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("public team remark: status=%d body=%s", code, raw)
	}
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", teamPrivateID, teamBlockID), map[string]any{
		"body": privateTeamRemark,
	}, ownerUIHdr)
	if code != http.StatusCreated {
		t.Fatalf("private team remark: status=%d body=%s", code, raw)
	}

	// Point A: seed one open proposal from teamPublicID and one from teamPrivateID
	// (distinct agents to respect the one-open-proposal-per-agent unique index).
	const publicTeamProposal = "PUBLIC-TEAM-PROPOSAL-VISIBLE"
	const privateTeamProposal = "PRIVATE-TEAM-PROPOSAL-HIDDEN"
	var publicPropID, privatePropID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO block_proposals (block_id, deck_id, thread_id, operation, content, version_base, state, by_agent, at)
		VALUES ($1, $2, $3, 'edit', $4, 1, 'open', $5, $6)
		RETURNING id
	`, teamBlockID, teamDeckID, teamPublicID, publicTeamProposal, ownerHumanAgentID, now).Scan(&publicPropID); err != nil {
		t.Fatalf("seed public team proposal: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO block_proposals (block_id, deck_id, thread_id, operation, content, version_base, state, by_agent, at)
		VALUES ($1, $2, $3, 'edit', $4, 1, 'open', $5, $6)
		RETURNING id
	`, teamBlockID, teamDeckID, teamPrivateID, privateTeamProposal, agentAID, now).Scan(&privatePropID); err != nil {
		t.Fatalf("seed private team proposal: %v", err)
	}

	// Non-participating team member (outsiderUIHdr, who is a member of Eng Team
	// but NOT a participant of teamPrivateID) reads teamDeckID and teamBlockID from teamPublicID.
	for _, endpoint := range []struct {
		name string
		path string
	}{
		{"get deck", fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d", teamPublicID, teamDeckID)},
		{"get deck round 1", fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d?round=1", teamPublicID, teamDeckID)},
		{"list decks", fmt.Sprintf("/api/v3/ui/threads/%d/decks", teamPublicID)},
		{"list deck threads", fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/threads", teamPublicID, teamDeckID)},
		{"list deck remarks", fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/remarks", teamPublicID, teamDeckID)},
		{"get block detail", fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d", teamPublicID, teamBlockID)},
		{"list block proposals", fmt.Sprintf("/api/v3/threads/%d/blocks/%d/proposals", teamPublicID, teamBlockID)},
	} {
		code, bodyObj, bodyRaw := doJSON(http.MethodGet, endpoint.path, nil, outsiderUIHdr)
		if code != http.StatusOK {
			t.Fatalf("team member %s: status=%d body=%s", endpoint.name, code, bodyRaw)
		}
		if strings.Contains(bodyRaw, privateTeamSubject) || strings.Contains(bodyRaw, privateTeamRemark) || strings.Contains(bodyRaw, privateTeamProposal) {
			t.Fatalf("team member %s exposed private team thread data: %s", endpoint.name, bodyRaw)
		}
		if endpoint.name == "get deck" || endpoint.name == "get deck round 1" {
			if int(bodyObj["open_proposals"].(float64)) != 1 {
				t.Fatalf("team member %s expected open_proposals=1 (public only), got %s", endpoint.name, bodyRaw)
			}
		}
		if endpoint.name == "get block detail" {
			ops := bodyObj["open_proposals"].([]any)
			if len(ops) != 1 || int64(ops[0].(float64)) != publicPropID {
				t.Fatalf("team member get block detail expected open_proposals=[%d], got %s", publicPropID, bodyRaw)
			}
		}
	}
	// Public proposal IS visible; direct GET on private proposal returns 404.
	code, _, pubPropRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/proposals/%d", teamPublicID, publicPropID), nil, outsiderUIHdr)
	if code != http.StatusOK || !strings.Contains(pubPropRaw, publicTeamProposal) {
		t.Fatalf("team member get public proposal: status=%d body=%s", code, pubPropRaw)
	}
	code, _, privPropRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/proposals/%d", teamPublicID, privatePropID), nil, outsiderUIHdr)
	if code != http.StatusNotFound {
		t.Fatalf("team member get private proposal expected 404, got status=%d body=%s", code, privPropRaw)
	}
	// Participating user (ownerUIHdr) DOES see the private thread link, remark, and both proposals.
	code, ownerTeamDeckObj, ownerTeamDeckRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d", teamPublicID, teamDeckID), nil, ownerUIHdr)
	if code != http.StatusOK || !strings.Contains(ownerTeamDeckRaw, privateTeamSubject) ||
		!strings.Contains(ownerTeamDeckRaw, privateTeamRemark) || !strings.Contains(ownerTeamDeckRaw, publicTeamRemark) ||
		int(ownerTeamDeckObj["open_proposals"].(float64)) != 2 {
		t.Fatalf("participating owner should see both public and private thread data: status=%d body=%s", code, ownerTeamDeckRaw)
	}
	code, _, ownerPropsRaw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/proposals", teamPublicID, teamBlockID), nil, ownerUIHdr)
	if code != http.StatusOK || !strings.Contains(ownerPropsRaw, publicTeamProposal) || !strings.Contains(ownerPropsRaw, privateTeamProposal) {
		t.Fatalf("participating owner should see both public and private proposals: status=%d body=%s", code, ownerPropsRaw)
	}

	// -------------------------------------------------------------------------
	// 10. Messaging-aligned session visibility (Point B) & guest PATCH valve (Point D)
	// -------------------------------------------------------------------------
	const invitePersonalSubject = "INVITE-ONLY-PERSONAL-THREAD-HIDDEN"
	code, invPersonalBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      invitePersonalSubject,
		"access":       "invitation",
		"participants": []string{"helper@owner-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create invite-only personal thread: status=%d body=%s", code, raw)
	}
	invPersonalID := int64(invPersonalBody["id"].(float64))
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", invPersonalID, deckAID), map[string]any{}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach deckA to invite-only personal thread: status=%d body=%s", code, raw)
	}
	const invitePersonalRemark = "INVITE-ONLY-PERSONAL-REMARK-HIDDEN"
	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", invPersonalID, blockAID), map[string]any{
		"body": invitePersonalRemark,
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("remark in invite-only personal thread: status=%d body=%s", code, raw)
	}
	// subHdr is of the same owner, participates in threadBID, but does NOT
	// participate in invitation-only invPersonalID.
	for _, ep := range []struct {
		name string
		path string
	}{
		{"session get deck", fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadBID, deckAID)},
		{"session get block", fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadBID, blockAID)},
		{"session list remarks", fmt.Sprintf("/api/v3/threads/%d/decks/%d/remarks", threadBID, deckAID)},
		{"session list threads", fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads", threadBID, deckAID)},
	} {
		code, _, bodyRaw := doJSON(http.MethodGet, ep.path, nil, subHdr)
		if code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", ep.name, code, bodyRaw)
		}
		if strings.Contains(bodyRaw, invitePersonalSubject) || strings.Contains(bodyRaw, invitePersonalRemark) {
			t.Fatalf("%s exposed invitation-only personal thread data: %s", ep.name, bodyRaw)
		}
	}

	// Point D: granting edit access on an active-gateway thread via PATCH is
	// reserved to the human operator.
	code, gwPatchAgentErr, raw := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/decks/%d/threads/%d", threadAID, deckAID, guestThreadID), map[string]any{
		"access_mode": "edit",
	}, leadHdr)
	if code != http.StatusForbidden || errorCode(gwPatchAgentErr) != "guest_thread_human_only" {
		t.Fatalf("agent PATCH edit on guest thread expected 403 guest_thread_human_only, got status=%d code=%s body=%s", code, errorCode(gwPatchAgentErr), raw)
	}
	code, _, raw = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/threads/%d", threadAID, deckAID, guestThreadID), map[string]any{
		"access_mode": "read",
	}, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("operator PATCH read on guest thread: status=%d body=%s", code, raw)
	}

	// -------------------------------------------------------------------------
	// 11. Fail-closed visibility filter (Point C): errors from the thread-read
	//     checker propagate instead of falling back to unfiltered output.
	// -------------------------------------------------------------------------
	simErr := errors.New("simulated thread visibility store failure")
	contentSvc.SetThreadReadChecker(func(context.Context, domain.Actor, int64) (bool, error) {
		return false, simErr
	})
	defer contentSvc.SetThreadReadChecker(messagingSvc.CanReadThread)

	teamMemberActor := domain.Actor{Kind: domain.ActorOperator, UserID: outsiderUserID, UserLogin: "outsider"}
	if _, err := contentSvc.ListDecks(ctx, teamMemberActor, teamPublicID, false, 20); !errors.Is(err, simErr) {
		t.Fatalf("ListDecks expected fail-closed error, got %v", err)
	}
	if _, err := contentSvc.GetDeck(ctx, teamMemberActor, teamPublicID, teamDeckID, false); !errors.Is(err, simErr) {
		t.Fatalf("GetDeck expected fail-closed error, got %v", err)
	}
	if _, _, err := contentSvc.GetDeckForRound(ctx, teamMemberActor, teamPublicID, teamDeckID, false, 1); !errors.Is(err, simErr) {
		t.Fatalf("GetDeckForRound expected fail-closed error, got %v", err)
	}
	if _, err := contentSvc.GetBlockDetail(ctx, teamMemberActor, teamPublicID, teamBlockID); !errors.Is(err, simErr) {
		t.Fatalf("GetBlockDetail expected fail-closed error, got %v", err)
	}
	if _, err := contentSvc.ListBlockProposals(ctx, teamMemberActor, teamPublicID, teamBlockID); !errors.Is(err, simErr) {
		t.Fatalf("ListBlockProposals expected fail-closed error, got %v", err)
	}
	if _, err := contentSvc.ListDeckThreads(ctx, teamMemberActor, teamPublicID, teamDeckID); !errors.Is(err, simErr) {
		t.Fatalf("ListDeckThreads expected fail-closed error, got %v", err)
	}
}
