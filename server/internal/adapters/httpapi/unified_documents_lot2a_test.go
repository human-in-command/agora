package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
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
	"agora/shared/apiv3"
)

func TestUnifiedDocumentsLot2AIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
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
	workerRepo := postgres.NewWorkerRepo(pool)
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
	workerSvc := app.NewWorkerService(txMgr, workerRepo, nil, ephemeral, clk, logger, app.DefaultWorkerConfig())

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

	// Seed two accounts (userA, userB) sharing a team so we can test both
	// same-account collaborative editing and cross-account refusal.
	var userAID, userBID, orgID, teamID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('owner-a', 'Owner A', 'owner-a@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userAID); err != nil {
		t.Fatalf("seed userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('owner-b', 'Owner B', 'owner-b@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&userBID); err != nil {
		t.Fatalf("seed userB: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Acme', $1) RETURNING id
	`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'admin', $3), ($1, $4, 'member', $3)
	`, orgID, userAID, now, userBID); err != nil {
		t.Fatalf("seed memberships: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, created_at) VALUES ($1, 'Core', $2) RETURNING id
	`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3), ($1, $4, $3)
	`, teamID, userAID, now, userBID); err != nil {
		t.Fatalf("seed team_members: %v", err)
	}

	rawUITok := "tok-lot2a-ui-owner-a"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(rawUITok), userAID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui_session: %v", err)
	}

	seedAgent := func(ownerID int64, machName, agentName, sessCode, rawTok string) (int64, int64, map[string]string) {
		var mID, aID, sID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, $2, 'machine', FALSE, FALSE, $3) RETURNING id
		`, ownerID, machName, now).Scan(&mID); err != nil {
			t.Fatalf("seed machine %s: %v", machName, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via) VALUES ($1, $2, $3, 'bootstrap')
		`, mID, app.SHA256Hex(rawTok), now); err != nil {
			t.Fatalf("seed token %s: %v", machName, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'ai', $2, 'agora', $3, $3) RETURNING id
		`, mID, agentName, now).Scan(&aID); err != nil {
			t.Fatalf("seed agent %s: %v", agentName, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
			VALUES ($1, $2, $3, 'cli', 'poll', $4, $4) RETURNING id
		`, aID, sessCode, agentName, now).Scan(&sID); err != nil {
			t.Fatalf("seed session %s: %v", agentName, err)
		}
		return aID, sID, map[string]string{
			"X-Agora-Token":   rawTok,
			"X-Agora-Session": sessCode,
		}
	}

	agentA1ID, sessA1ID, hdrA1 := seedAgent(userAID, "box-a1", "alpha", "aaa01", "tok-lot2a-a1")
	agentA2ID, sessA2ID, hdrA2 := seedAgent(userAID, "box-a2", "beta", "aaa02", "tok-lot2a-a2")
	agentBID, sessBID, hdrB := seedAgent(userBID, "box-b1", "gamma", "bbb01", "tok-lot2a-b1")

	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, team_id, created_by, state, access, created_at, last_activity_at)
		VALUES ('Lot 2A Thread', 'team', $1, $2, 'open', 'free', $3, $3) RETURNING id
	`, teamID, agentA1ID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5),
		       ($6, $2, 'both', $3, $4, $7),
		       ($8, $2, 'both', $9, $4, $10)
	`, agentA1ID, teamID, userAID, now, sessA1ID, agentA2ID, sessA2ID, agentBID, userBID, sessBID); err != nil {
		t.Fatalf("seed team availabilities: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'creator', $4, 0),
		       ($1, $5, $6, 'member', $4, 0),
		       ($1, $7, $8, 'member', $4, 0)
	`, threadID, agentA1ID, sessA1ID, now, agentA2ID, sessA2ID, agentBID, sessBID); err != nil {
		t.Fatalf("seed participants: %v", err)
	}

	uiHdr := map[string]string{
		"Cookie":            "agora_interface=" + rawUITok,
		"X-Agora-Interface": "1",
	}

	doJSON := func(method, path string, payload any, headers map[string]string) (int, map[string]any) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			body = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, body)
		req.RemoteAddr = "127.0.0.1:1234"
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		if len(rec.Body.Bytes()) > 0 {
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
		}
		return rec.Code, out
	}

	countThreadMessages := func() int {
		t.Helper()
		var c int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1`, threadID).Scan(&c); err != nil {
			t.Fatalf("count messages: %v", err)
		}
		return c
	}

	pngBytes, err := base64.StdEncoding.DecodeString(samplePNGBase64)
	if err != nil {
		t.Fatalf("decode sample png: %v", err)
	}

	// 1. Draft -> 4 add file (0 thread pills) -> ready (1 thread pill) + empty_round check.
	t.Run("DraftToReadyAndWithdraw", func(t *testing.T) {
		beforeMsgs := countThreadMessages()

		code, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title": "Visual Review",
			"state": "draft",
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("create draft deck: status=%d body=%v", code, body)
		}
		deckID := int64(body["id"].(float64))
		if body["state"] != "draft" || int(body["round"].(float64)) != 1 {
			t.Fatalf("unexpected draft deck state/round: %v", body)
		}

		// Empty draft cannot be marked ready -> 422 empty_round.
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), nil, hdrA1)
		if code != http.StatusUnprocessableEntity || body["error"] != string(apiv3.CodeEmptyRound) {
			t.Fatalf("ready on empty draft: status=%d body=%v, want 422 %s", code, body, apiv3.CodeEmptyRound)
		}

		// Add 4 files while draft -> 0 thread pills!
		for i := 1; i <= 4; i++ {
			req := httptest.NewRequest(
				http.MethodPost,
				fmt.Sprintf("/api/v3/threads/%d/decks/%d/files?name=shot-%d.png", threadID, deckID, i),
				bytes.NewReader(pngBytes),
			)
			req.Header.Set("Content-Type", "image/png")
			for k, v := range hdrA1 {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("add deck file %d: status=%d body=%s", i, rec.Code, rec.Body.String())
			}
			var fResp map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &fResp)
			if int(fResp["round"].(float64)) != 1 {
				t.Fatalf("add deck file %d round=%v, want 1", i, fResp["round"])
			}
		}
		if got := countThreadMessages(); got != beforeMsgs {
			t.Fatalf("expected 0 thread messages while draft, got %d new messages", got-beforeMsgs)
		}

		// Mark ready -> exactly 1 system pill in thread!
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("mark ready: status=%d body=%v", code, body)
		}
		if int(body["round"].(float64)) != 1 || int(body["blocks"].(float64)) != 4 || int(body["files"].(float64)) != 4 {
			t.Fatalf("unexpected ready payload: %v", body)
		}
		if got := countThreadMessages(); got != beforeMsgs+1 {
			t.Fatalf("expected exactly 1 system message on ready, got %d", got-beforeMsgs)
		}
		var ev string
		var evData map[string]any
		var evRaw []byte
		if err := pool.QueryRow(ctx, `
			SELECT event, event_data FROM messages WHERE thread_id = $1 ORDER BY id DESC LIMIT 1
		`, threadID).Scan(&ev, &evRaw); err != nil {
			t.Fatalf("load ready message: %v", err)
		}
		_ = json.Unmarshal(evRaw, &evData)
		if ev != "document" || evData["action"] != "ready" || int(evData["blocs"].(float64)) != 4 || int(evData["fichiers"].(float64)) != 4 {
			t.Fatalf("unexpected ready event_data: event=%s data=%v", ev, evData)
		}

		// Withdraw before human opens -> succeeds (back to draft).
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), map[string]any{
			"withdraw": true,
		}, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("withdraw before review: status=%d body=%v", code, body)
		}
		deckObj := body["deck"].(map[string]any)
		if deckObj["state"] != "draft" {
			t.Fatalf("expected state=draft after withdraw, got %v", deckObj["state"])
		}

		// Mark ready again, then human opens the deck -> withdraw blocked with 409 review_started!
		code, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("re-ready status=%d", code)
		}
		clk.Advance(2 * time.Minute)
		if _, err := pool.Exec(ctx, `
			INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at)
			VALUES ($1, $2, $3, $3)
			ON CONFLICT (user_id, deck_id) DO UPDATE SET opened_at = EXCLUDED.opened_at
		`, userAID, deckID, clk.Now().UTC()); err != nil {
			t.Fatalf("seed deck_reads opened_at: %v", err)
		}
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), map[string]any{
			"withdraw": true,
		}, hdrA1)
		if code != http.StatusConflict || body["error"] != string(apiv3.CodeReviewStarted) {
			t.Fatalf("withdraw after open: status=%d body=%v, want 409 %s", code, body, apiv3.CodeReviewStarted)
		}
	})

	// 2. Rounds, block_decided, stale_version details, reply_to remarks, GET ?round=N.
	t.Run("RoundsBlockDecidedAndStaleVersion", func(t *testing.T) {
		code, deckBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title": "Round Lifecycle Doc",
			"state": "draft",
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%v", code, deckBody)
		}
		deckID := int64(deckBody["id"].(float64))

		code, blkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":    "text",
			"content": "Round 1 content",
			"choices": []string{"Kept", "To redo*", "Discarded"},
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("add block: status=%d body=%v", code, blkBody)
		}
		blockID := int64(blkBody["id"].(float64))

		// Mark ready.
		code, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("mark ready: status=%d", code)
		}

		// Operator gives verdict to_redo on block.
		code, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadID, blockID), map[string]any{
			"status":  "to_redo",
			"version": 1,
		}, uiHdr)
		if code != http.StatusOK {
			t.Fatalf("set verdict: status=%d", code)
		}

		// Stale version on PATCH includes current_version, current_by, current_at.
		code, staleBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), map[string]any{
			"version": 1,
			"content": "Stale attempt",
		}, hdrA1)
		if code != http.StatusConflict || staleBody["error"] != string(apiv3.CodeStaleVersion) {
			t.Fatalf("stale version: status=%d body=%v", code, staleBody)
		}
		details, _ := staleBody["details"].(map[string]any)
		if details == nil || int(details["current_version"].(float64)) != 2 || details["current_at"] == nil {
			t.Fatalf("stale_version missing expected details: %v", staleBody)
		}

		// Editing decided block while deck is still ready -> allowed in place, resets status to to_review,
		// and exposes previous_verdict + previous_content.
		code, decidedBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), map[string]any{
			"version": 2,
			"content": "In-place update during round 1",
		}, hdrA1)
		if code != http.StatusOK || decidedBody["status"] != "to_review" {
			t.Fatalf("decided block in-place edit: status=%d body=%v, want 200 status=to_review", code, decidedBody)
		}
		if pv, _ := decidedBody["previous_verdict"].(map[string]any); pv == nil || pv["status"] != "to_redo" {
			t.Fatalf("decided block in-place edit missing previous_verdict=to_redo: %v", decidedBody)
		}

		// Remark + reply_to in round 1.
		code, rem1Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, blockID), map[string]any{
			"body": "Initial remark",
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("add remark 1: status=%d body=%v", code, rem1Body)
		}
		rem1ID := int64(rem1Body["remark"].(map[string]any)["id"].(float64))

		code, rem2Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, blockID), map[string]any{
			"body":     "Reply to remark 1",
			"reply_to": rem1ID,
		}, hdrA2)
		if code != http.StatusCreated {
			t.Fatalf("add remark reply: status=%d body=%v", code, rem2Body)
		}
		if int64(rem2Body["remark"].(map[string]any)["reply_to"].(float64)) != rem1ID {
			t.Fatalf("expected reply_to=%d, got %v", rem1ID, rem2Body["remark"])
		}

		// Operator sends feedback -> state becomes reviewed.
		code, fbBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/feedback", threadID, deckID), map[string]any{
			"action": "send",
		}, uiHdr)
		if code != http.StatusOK {
			t.Fatalf("send feedback: status=%d body=%v", code, fbBody)
		}

		// Editing block after review opens Round 2 in draft and resets status to to_review.
		code, editBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), map[string]any{
			"version": 3,
			"content": "Round 2 revised content",
		}, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("edit after review: status=%d body=%v", code, editBody)
		}
		if editBody["status"] != "to_review" {
			t.Fatalf("expected status reset to to_review, got %v", editBody["status"])
		}

		// Add a second block in Round 2 (stays in draft, round=2).
		code, blk2Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":    "text",
			"content": "Round 2 new block",
		}, hdrA2)
		if code != http.StatusCreated || int(blk2Body["round"].(float64)) != 2 {
			t.Fatalf("add round 2 block: status=%d body=%v", code, blk2Body)
		}

		// GET ?round=1 returns only Round 1 block with its Round 1 content & verdict.
		code, r1Deck := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d?round=1", threadID, deckID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("GET round 1: status=%d body=%v", code, r1Deck)
		}
		r1Blocks := r1Deck["blocks"].([]any)
		if len(r1Blocks) != 1 {
			t.Fatalf("round 1 blocks len=%d, want 1", len(r1Blocks))
		}
		if r1Blocks[0].(map[string]any)["content"] != "In-place update during round 1" {
			t.Fatalf("round 1 block content=%v, want 'In-place update during round 1'", r1Blocks[0].(map[string]any)["content"])
		}
		roundsList := r1Deck["rounds"].([]any)
		if len(roundsList) != 2 {
			t.Fatalf("expected 2 rounds in summary, got %d", len(roundsList))
		}

		// GET current round (round 2) returns both blocks and state=draft.
		code, r2Deck := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadID, deckID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("GET round 2: status=%d body=%v", code, r2Deck)
		}
		if r2Deck["state"] != "draft" || int(r2Deck["round"].(float64)) != 2 {
			t.Fatalf("expected state=draft round=2, got state=%v round=%v", r2Deck["state"], r2Deck["round"])
		}
		if len(r2Deck["blocks"].([]any)) != 2 {
			t.Fatalf("expected 2 blocks in round 2, got %d", len(r2Deck["blocks"].([]any)))
		}
	})

	// 3. D4 Permissions: same-account agent edits OK, cross-account agent gets 403 not_same_account.
	t.Run("D4SameAccountVsCrossAccount", func(t *testing.T) {
		code, deckBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title": "Team Collab Deck",
			"state": "draft",
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%v", code, deckBody)
		}
		deckID := int64(deckBody["id"].(float64))

		// Same-account agentA2 can add and edit blocks.
		code, blkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":    "text",
			"content": "Written by beta",
		}, hdrA2)
		if code != http.StatusCreated {
			t.Fatalf("same-account add block: status=%d body=%v", code, blkBody)
		}
		blockID := int64(blkBody["id"].(float64))

		// Cross-account agentB gets 403 not_same_account on add block, edit block, ready.
		code, errBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":    "text",
			"content": "Cross-account hijack",
		}, hdrB)
		if code != http.StatusForbidden || errBody["error"] != string(apiv3.CodeNotSameAccount) {
			t.Fatalf("cross-account add block: status=%d body=%v, want 403 %s", code, errBody, apiv3.CodeNotSameAccount)
		}

		code, errBody = doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), map[string]any{
			"version": 1,
			"content": "Cross-account edit",
		}, hdrB)
		if code != http.StatusForbidden || errBody["error"] != string(apiv3.CodeNotSameAccount) {
			t.Fatalf("cross-account patch block: status=%d body=%v, want 403 %s", code, errBody, apiv3.CodeNotSameAccount)
		}

		code, errBody = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/ready", threadID, deckID), nil, hdrB)
		if code != http.StatusForbidden || errBody["error"] != string(apiv3.CodeNotSameAccount) {
			t.Fatalf("cross-account ready: status=%d body=%v, want 403 %s", code, errBody, apiv3.CodeNotSameAccount)
		}

		// Cross-account agentB CAN still leave a remark.
		code, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, blockID), map[string]any{
			"body": "Constructive feedback from partner account",
		}, hdrB)
		if code != http.StatusCreated {
			t.Fatalf("cross-account remark: status=%d, want 201", code)
		}
	})

	// 4. Files on Messages: carrier=false + POST /messages files:[a,b] + 422 file_not_attachable.
	t.Run("FilesOnMessagesAndValidation", func(t *testing.T) {
		beforeMsgs := countThreadMessages()

		uploadNoCarrier := func(name string, hdr map[string]string) int64 {
			t.Helper()
			req := httptest.NewRequest(
				http.MethodPost,
				fmt.Sprintf("/api/v3/threads/%d/attachments?name=%s&carrier=false", threadID, name),
				bytes.NewReader(pngBytes),
			)
			req.Header.Set("Content-Type", "image/png")
			for k, v := range hdr {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("upload %s carrier=false: status=%d body=%s", name, rec.Code, rec.Body.String())
			}
			var resp map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			att := resp["attachment"].(map[string]any)
			if att["message_id"] != nil {
				t.Fatalf("expected message_id=nil for carrier=false, got %v", att["message_id"])
			}
			return int64(att["id"].(float64))
		}

		att1 := uploadNoCarrier("a.png", hdrA1)
		att2 := uploadNoCarrier("b.png", hdrA1)
		if got := countThreadMessages(); got != beforeMsgs {
			t.Fatalf("expected 0 carrier messages, got %d new messages", got-beforeMsgs)
		}

		// Post message with empty text + files:[att1, att2] -> 1 message, 0 carrier!
		code, msgBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "",
			"files":   []int64{att1, att2},
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("post message with files: status=%d body=%v", code, msgBody)
		}
		if got := countThreadMessages(); got != beforeMsgs+1 {
			t.Fatalf("expected 1 message total, got %d", got-beforeMsgs)
		}
		msgID := int64(msgBody["message"].(map[string]any)["id"].(float64))

		// GET /messages returns files array & carrier: false.
		code, listBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), nil, hdrA1)
		if code != http.StatusOK {
			t.Fatalf("GET messages: status=%d body=%v", code, listBody)
		}
		found := false
		for _, rawItem := range listBody["items"].([]any) {
			it := rawItem.(map[string]any)
			if int64(it["id"].(float64)) == msgID {
				found = true
				if it["carrier"] != false {
					t.Fatalf("expected carrier=false, got %v", it["carrier"])
				}
				files := it["files"].([]any)
				if len(files) != 2 {
					t.Fatalf("expected 2 files on message, got %d", len(files))
				}
			}
		}
		if !found {
			t.Fatalf("posted message %d not found in GET /messages", msgID)
		}

		// Re-attaching already-carried attachment -> 422 file_not_attachable.
		code, errBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "reuse attempt",
			"files":   []int64{att1},
		}, hdrA1)
		if code != http.StatusUnprocessableEntity || errBody["error"] != string(apiv3.CodeFileNotAttachable) {
			t.Fatalf("re-attach file: status=%d body=%v, want 422 %s", code, errBody, apiv3.CodeFileNotAttachable)
		}

		// Another agent catches up, then tries to attach att3 uploaded by agentA1 -> 422 file_not_attachable.
		att3 := uploadNoCarrier("c.png", hdrA1)
		doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), nil, hdrA2)
		code, errBody = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "steal file",
			"files":   []int64{att3},
		}, hdrA2)
		if code != http.StatusUnprocessableEntity || errBody["error"] != string(apiv3.CodeFileNotAttachable) {
			t.Fatalf("cross-agent attach file: status=%d body=%v, want 422 %s", code, errBody, apiv3.CodeFileNotAttachable)
		}
	})

	// 5. Choices validation (422 invalid_choices) and agents audience forced ready.
	t.Run("InvalidChoicesAndAgentsAudience", func(t *testing.T) {
		badCases := []struct {
			name    string
			choices []map[string]any
		}{
			{"too few", []map[string]any{{"key": "only", "label": "Only"}}},
			{"too many", []map[string]any{
				{"key": "a", "label": "A"},
				{"key": "b", "label": "B"},
				{"key": "c", "label": "C"},
				{"key": "d", "label": "D"},
				{"key": "e", "label": "E"},
			}},
			{"duplicate key", []map[string]any{
				{"key": "ok", "label": "OK 1"},
				{"key": "ok", "label": "OK 2"},
			}},
			{"reserved to_review", []map[string]any{
				{"key": "to_review", "label": "Later"},
				{"key": "done", "label": "Done"},
			}},
		}
		code, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title": "Bad choices",
		}, hdrA1)
		if code != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%v", code, body)
		}
		badDeckID := int64(body["id"].(float64))
		for _, tc := range badCases {
			code, errBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, badDeckID), map[string]any{
				"type":    "text",
				"content": tc.name,
				"choices": tc.choices,
			}, hdrA1)
			if code != http.StatusUnprocessableEntity || errBody["error"] != string(apiv3.CodeInvalidChoices) {
				t.Fatalf("case %q: status=%d body=%v, want 422 %s", tc.name, code, errBody, apiv3.CodeInvalidChoices)
			}
		}

		// audience=agents with state=draft must be forced to state=ready.
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title":    "Agent Note",
			"audience": "agents",
			"state":    "draft",
		}, hdrA1)
		if code != http.StatusCreated || body["state"] != "ready" {
			t.Fatalf("agents audience deck: status=%d state=%v, want 201 ready", code, body["state"])
		}
		code, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, int64(body["id"].(float64))), map[string]any{
			"type": "text", "content": "Agents take no decision", "choices": []string{"Yes", "No"},
		}, hdrA1)
		if code != http.StatusUnprocessableEntity || body["error"] != string(apiv3.CodeInvalidChoices) {
			t.Fatalf("choices on an agents deck: status=%d body=%v, want 422 %s", code, body, apiv3.CodeInvalidChoices)
		}
	})

	// 6. Alias telemetry header X-Agora-Alias and unattached attachment sweeper.
	t.Run("AliasTelemetryAndAttachmentSweeper", func(t *testing.T) {
		logBuf.Reset()
		hdrWithAlias := map[string]string{
			"X-Agora-Token":   hdrA1["X-Agora-Token"],
			"X-Agora-Session": hdrA1["X-Agora-Session"],
			"X-Agora-Alias":   "deposer",
		}
		code, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), nil, hdrWithAlias)
		if code != http.StatusOK {
			t.Fatalf("GET decks with alias: status=%d", code)
		}
		logged := logBuf.String()
		if !strings.Contains(logged, "alias used") || !strings.Contains(logged, "alias=deposer") {
			t.Fatalf("expected alias telemetry log, got: %s", logged)
		}

		// Seed an unattached carrier=false attachment older than 24h and verify sweeper archives it.
		var orphanAttID int64
		oldTime := clk.Now().UTC().Add(-25 * time.Hour)
		if err := pool.QueryRow(ctx, `
			INSERT INTO attachments (thread_id, message_id, name, content_type, size_bytes, sha256, object_key, created_by, created_at)
			VALUES ($1, NULL, 'orphan.png', 'image/png', 10, $2, 'threads/1/orphan.png', $3, $4)
			RETURNING id
		`, threadID, app.SHA256Hex("orphan"), agentA1ID, oldTime).Scan(&orphanAttID); err != nil {
			t.Fatalf("seed orphan attachment: %v", err)
		}
		if _, err := workerSvc.RunSweeperTick(ctx); err != nil {
			t.Fatalf("RunSweeperTick: %v", err)
		}
		var archivedAt *time.Time
		var archivedBy *string
		if err := pool.QueryRow(ctx, `SELECT archived_at, archived_by FROM attachments WHERE id = $1`, orphanAttID).Scan(&archivedAt, &archivedBy); err != nil {
			t.Fatalf("query orphan attachment: %v", err)
		}
		if archivedAt == nil || archivedBy == nil || *archivedBy != "sweeper" {
			t.Fatalf("expected orphan attachment archived by sweeper, got archived_at=%v archived_by=%v", archivedAt, archivedBy)
		}
	})
}
