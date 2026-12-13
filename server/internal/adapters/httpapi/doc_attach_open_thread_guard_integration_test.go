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
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestDocAttachOpenThreadResolutionAndAgentsGuardIntegration(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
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

	doJSON := func(method, target string, payload any, headers map[string]string) (int, map[string]any, string) {
		t.Helper()
		var bodyReader io.Reader
		ct := ""
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			bodyReader = bytes.NewReader(raw)
			ct = "application/json"
		}
		req := httptest.NewRequest(method, target, bodyReader)
		req.RemoteAddr = "127.0.0.1:1234"
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		respBytes := rec.Body.Bytes()
		var parsed map[string]any
		_ = json.Unmarshal(respBytes, &parsed)
		return rec.Code, parsed, string(respBytes)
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

	findDocItem := func(body map[string]any, deckID int64) (map[string]any, bool) {
		items, ok := body["items"].([]any)
		if !ok {
			return nil, false
		}
		for _, rawItem := range items {
			m, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			if idFloat, ok := m["id"].(float64); ok && int64(idFloat) == deckID {
				return m, true
			}
		}
		return nil, false
	}

	// Seed owner user, UI session, machine, human agent, and coding agent session.
	var ownerUserID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('guard-owner', 'Guard Owner', 'guard-owner@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&ownerUserID); err != nil {
		t.Fatalf("seed owner user: %v", err)
	}

	ownerUITok := "tok-guard-owner-ui"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(ownerUITok), ownerUserID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui session: %v", err)
	}
	ownerUIHdr := map[string]string{
		"Cookie":            "agora_interface=" + ownerUITok,
		"X-Agora-Interface": "1",
	}

	ownerMachineTok := "tok-guard-owner-machine"
	var ownerMachineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'guard-host', 'machine', FALSE, FALSE, $2) RETURNING id
	`, ownerUserID, now).Scan(&ownerMachineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap')
	`, ownerMachineID, app.SHA256Hex(ownerMachineTok), now); err != nil {
		t.Fatalf("seed machine token: %v", err)
	}

	var leadAgentID, helperAgentID, humanAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'lead', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&leadAgentID); err != nil {
		t.Fatalf("seed lead agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'helper', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&helperAgentID); err != nil {
		t.Fatalf("seed helper agent: %v", err)
	}
	_ = helperAgentID
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'guard-owner', 'none', $2, $3, $3) RETURNING id
	`, ownerMachineID, ownerUserID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'grd01', 'Lead', 'cli', 'poll', $2, $2)
	`, leadAgentID, now); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	leadHdr := map[string]string{
		"X-Agora-Token":   ownerMachineTok,
		"X-Agora-Session": "grd01",
	}

	// 1. Create a private invitation-only origin thread without a human, add two
	//    audience="agents" decks, then close the origin thread.
	code, originBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Closed Private Origin",
		"access":       "invitation",
		"participants": []string{"helper@guard-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create origin thread: status=%d body=%s", code, raw)
	}
	originThreadID := int64(originBody["id"].(float64))

	createAgentsDeck := func(title string) int64 {
		t.Helper()
		c, body, r := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", originThreadID), map[string]any{
			"title":    title,
			"nature":   "read",
			"audience": "agents",
			"state":    "ready",
		}, leadHdr)
		if c != http.StatusCreated {
			t.Fatalf("create agents deck %q: status=%d body=%s", title, c, r)
		}
		deckID := int64(body["id"].(float64))
		c, _, r = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", originThreadID, deckID), map[string]any{
			"type":    "text",
			"content": "Details for " + title,
		}, leadHdr)
		if c != http.StatusCreated {
			t.Fatalf("add block to agents deck %q: status=%d body=%s", title, c, r)
		}
		return deckID
	}
	deckConfirmID := createAgentsDeck("Agents Note Kept")
	deckPromoteID := createAgentsDeck("Agents Note Promoted")

	code, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", originThreadID), map[string]any{
		"conclusion": "Batch finished",
	}, leadHdr)
	if code != http.StatusOK {
		t.Fatalf("close origin thread: status=%d body=%s", code, raw)
	}

	// 2. Create an open agent-only thread and an open thread with active human participation.
	code, agentOpenBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Open Agent-Only Thread",
		"access":       "free",
		"participants": []string{"helper@guard-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create open agent-only thread: status=%d body=%s", code, raw)
	}
	agentOpenThreadID := int64(agentOpenBody["id"].(float64))

	code, humanOpenBody, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Open Human Thread",
		"access":       "free",
		"participants": []string{"helper@guard-host"},
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("create open human thread: status=%d body=%s", code, raw)
	}
	humanOpenThreadID := int64(humanOpenBody["id"].(float64))

	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at)
		VALUES ($1, $2, 'member', $3)
	`, humanOpenThreadID, humanAgentID, now); err != nil {
		t.Fatalf("add human participant to open thread: %v", err)
	}

	// 3. Attaching an agents deck to an agent-only thread succeeds without flags.
	code, attachAgentOnlyBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", agentOpenThreadID, deckConfirmID), map[string]any{}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach agents deck to agent-only thread: status=%d body=%s", code, raw)
	}
	if attachAgentOnlyBody["audience"] != "agents" {
		t.Fatalf("expected audience=agents, got %s", raw)
	}

	// 4. Attaching an agents deck to a human thread without flags fails with 409 agents_doc_in_human_thread.
	code, guardBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", humanOpenThreadID, deckConfirmID), map[string]any{}, leadHdr)
	if code != http.StatusConflict || errorCode(guardBody) != "agents_doc_in_human_thread" {
		t.Fatalf("expected 409 agents_doc_in_human_thread, got status=%d code=%s body=%s", code, errorCode(guardBody), raw)
	}
	whatToDo, _ := guardBody["what_to_do"].(string)
	if !strings.Contains(whatToDo, "--for human") || !strings.Contains(whatToDo, "--confirm") {
		t.Fatalf("expected what_to_do to mention --for human and --confirm, got %s", raw)
	}

	// 5. Attaching with confirm=true succeeds and keeps audience="agents".
	clk.Advance(time.Minute)
	code, confirmBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", humanOpenThreadID, deckConfirmID), map[string]any{
		"confirm": true,
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach with confirm=true: status=%d body=%s", code, raw)
	}
	if confirmBody["audience"] != "agents" {
		t.Fatalf("confirm=true must keep audience=agents, got %s", raw)
	}

	// Resolution must prefer the open thread with active human participation over
	// both the closed origin thread AND the earlier-attached open agent-only thread.
	code, resolveBody, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/decks/%d/thread", deckConfirmID), nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/decks/%d/thread: status=%d body=%s", deckConfirmID, code, raw)
	}
	if got := int64(resolveBody["thread_id"].(float64)); got != humanOpenThreadID {
		t.Fatalf("handleUIDeckThread resolved to %d, want open human thread %d (origin=%d, agentOpen=%d)", got, humanOpenThreadID, originThreadID, agentOpenThreadID)
	}

	// Documents inbox: deckConfirmID stays in view=notes (not view=for_me), and resolves to humanOpenThreadID.
	code, notesBody, raw := doJSON(http.MethodGet, "/api/v3/ui/documents?view=notes", nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/documents?view=notes: status=%d body=%s", code, raw)
	}
	noteItem, ok := findDocItem(notesBody, deckConfirmID)
	if !ok {
		t.Fatalf("expected deck %d in view=notes, got %s", deckConfirmID, raw)
	}
	if got := int64(noteItem["thread_id"].(float64)); got != humanOpenThreadID {
		t.Fatalf("loadDeckInboxItems resolved deck %d to thread %d, want open human thread %d", deckConfirmID, got, humanOpenThreadID)
	}
	if noteItem["audience"] != "agents" {
		t.Fatalf("expected deck %d audience=agents in inbox, got %v", deckConfirmID, noteItem["audience"])
	}

	code, forMeBefore, raw := doJSON(http.MethodGet, "/api/v3/ui/documents?view=for_me", nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/documents?view=for_me: status=%d body=%s", code, raw)
	}
	if _, found := findDocItem(forMeBefore, deckConfirmID); found {
		t.Fatalf("agents deck %d must not appear in view=for_me before promotion", deckConfirmID)
	}

	// 6. Attaching deckPromoteID with audience="human" atomically promotes it to human
	//    and makes it visible in view=for_me under the open human thread.
	code, promoteBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", humanOpenThreadID, deckPromoteID), map[string]any{
		"audience": "human",
	}, leadHdr)
	if code != http.StatusCreated {
		t.Fatalf("attach with audience=human: status=%d body=%s", code, raw)
	}
	if promoteBody["audience"] != "human" {
		t.Fatalf("audience=human must promote deck, got %s", raw)
	}

	code, resolvePromoted, raw := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/decks/%d/thread", deckPromoteID), nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/decks/%d/thread: status=%d body=%s", deckPromoteID, code, raw)
	}
	if got := int64(resolvePromoted["thread_id"].(float64)); got != humanOpenThreadID {
		t.Fatalf("promoted deck resolved to thread %d, want %d", got, humanOpenThreadID)
	}

	code, forMeAfter, raw := doJSON(http.MethodGet, "/api/v3/ui/documents?view=for_me", nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/documents?view=for_me: status=%d body=%s", code, raw)
	}
	promotedItem, ok := findDocItem(forMeAfter, deckPromoteID)
	if !ok {
		t.Fatalf("expected promoted deck %d in view=for_me, got %s", deckPromoteID, raw)
	}
	if got := int64(promotedItem["thread_id"].(float64)); got != humanOpenThreadID {
		t.Fatalf("promoted deck in view=for_me resolved to thread %d, want %d", got, humanOpenThreadID)
	}
	if promotedItem["audience"] != "human" {
		t.Fatalf("expected promoted deck audience=human, got %v", promotedItem["audience"])
	}

	// 7. Re-attaching deckConfirmID with audience="human" returns 200 (already=true)
	//    and promotes it into view=for_me atomically.
	code, reattachBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/attach", humanOpenThreadID, deckConfirmID), map[string]any{
		"audience": "human",
	}, leadHdr)
	if code != http.StatusOK {
		t.Fatalf("re-attach with audience=human: status=%d body=%s", code, raw)
	}
	if reattachBody["already"] != true || reattachBody["audience"] != "human" {
		t.Fatalf("expected already=true and audience=human, got %s", raw)
	}

	code, forMeFinal, raw := doJSON(http.MethodGet, "/api/v3/ui/documents?view=for_me", nil, ownerUIHdr)
	if code != http.StatusOK {
		t.Fatalf("GET /ui/documents?view=for_me (final): status=%d body=%s", code, raw)
	}
	if _, ok := findDocItem(forMeFinal, deckConfirmID); !ok {
		t.Fatalf("expected re-attached promoted deck %d in view=for_me, got %s", deckConfirmID, raw)
	}
}
