package httpapi_test

import (
	"context"
	"encoding/json"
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

func TestUIForYouIncludesCustomChoicesReadyDecksOnly(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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

	// Seed operator user, UI session, machine, AI agent, and thread.
	var userID, machineID, agentID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('reviewer', 'Reviewer', 'reviewer@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	rawTok := "tok-for-you-unified-test"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(rawTok), userID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui_session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox', 'machine', TRUE, FALSE, $2) RETURNING id
	`, userID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author', 'agora', NULL, $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, state, scope, created_at, last_activity_at)
		VALUES ('For You Decks', $1, $2, 'open', 'personal', $3, $3) RETURNING id
	`, userID, agentID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	seedDeckWithBlock := func(title string, choiceJSON *string, state, audience string) int64 {
		var deckID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_at, nature, choice, audience, state)
			VALUES ($1, $2, $3, $4, 'decide', $5::jsonb, $6, $7) RETURNING id
		`, threadID, title, agentID, now, choiceJSON, audience, state).Scan(&deckID); err != nil {
			t.Fatalf("seed deck %q: %v", title, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
			VALUES ($1, $2, 1, 1, 'text', 'Please review this option.', 'to_review', 1, $3, $3, $3, $4, $4)
		`, deckID, threadID, agentID, now); err != nil {
			t.Fatalf("seed block for %q: %v", title, err)
		}
		return deckID
	}

	customChoice := `[{"key":"ship","label":"Ship it","resume":false},{"key":"revise","label":"Revise","resume":true}]`
	readyCustomID := seedDeckWithBlock("Ready Custom Choices", &customChoice, "ready", "human")
	readyDefaultID := seedDeckWithBlock("Ready Default Choices", nil, "ready", "human")
	draftID := seedDeckWithBlock("Draft Deck", &customChoice, "draft", "human")
	reviewedID := seedDeckWithBlock("Reviewed Deck", &customChoice, "reviewed", "human")
	agentsID := seedDeckWithBlock("Agents Audience Deck", &customChoice, "ready", "agents")

	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/for-you", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Cookie", "agora_interface="+rawTok)
	req.Header.Set("X-Agora-Interface", "1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/for-you status=%d body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Decks []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"decks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode for-you response: %v", err)
	}

	gotIDs := make(map[int64]bool, len(payload.Decks))
	for _, d := range payload.Decks {
		gotIDs[d.ID] = true
	}
	if !gotIDs[readyCustomID] {
		t.Errorf("expected ready custom-choice deck %d to appear in for-you, got %+v", readyCustomID, payload.Decks)
	}
	if !gotIDs[readyDefaultID] {
		t.Errorf("expected ready default-choice deck %d to appear in for-you, got %+v", readyDefaultID, payload.Decks)
	}
	if gotIDs[draftID] {
		t.Errorf("did not expect draft deck %d in for-you", draftID)
	}
	if gotIDs[reviewedID] {
		t.Errorf("did not expect reviewed deck %d in for-you", reviewedID)
	}
	if gotIDs[agentsID] {
		t.Errorf("did not expect agents-audience deck %d in for-you", agentsID)
	}
}

func TestRedeliveredReadyDeckReappearsAfterPriorFiling(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 20, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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

	var userID, machineID, agentID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('reviewer2', 'Reviewer Two', 'reviewer2@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	rawTok := "tok-redelivered-ready-deck-test"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(rawTok), userID, now, now.Add(48*time.Hour)); err != nil {
		t.Fatalf("seed ui_session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox2', 'machine', TRUE, FALSE, $2) RETURNING id
	`, userID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author2', 'agora', NULL, $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, state, scope, created_at, last_activity_at)
		VALUES ('Redelivered Decks', $1, $2, 'open', 'personal', $3, $3) RETURNING id
	`, userID, agentID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	getJSON := func(path string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Cookie", "agora_interface="+rawTok)
		req.Header.Set("X-Agora-Interface", "1")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode GET %s: %v", path, err)
		}
		return out
	}

	// Case 1: Deck decided and filed in round 1, then marked ready again via MarkDeckReady
	// without adding any new block IDs after max_block_id.
	var deck1ID, block1ID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_at, nature, audience, state, round, reviewed_at)
		VALUES ($1, 'Round 2 Marked Ready', $2, $3, 'decide', 'human', 'reviewed', 1, $3) RETURNING id
	`, threadID, agentID, now).Scan(&deck1ID); err != nil {
		t.Fatalf("seed deck1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, 1, 1, 'text', 'Initial proposal block.', 'to_review', 1, $3, $3, $3, $4, $4) RETURNING id
	`, deck1ID, threadID, agentID, now).Scan(&block1ID); err != nil {
		t.Fatalf("seed block1: %v", err)
	}
	filedAt := now.Add(time.Minute)
	if _, err := pool.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at, filed_at, filed_comment, dismissed_at)
		VALUES ($1, $2, $3, $4, 999999, 999999, $3, $3, 'decided', $3)
	`, userID, deck1ID, filedAt, block1ID); err != nil {
		t.Fatalf("seed deck1 read: %v", err)
	}

	// Before re-delivery, deck1 must be hidden from both to_decide and for-you.
	docsBefore := getJSON("/api/v3/ui/documents?view=to_decide")
	itemsBefore, ok := docsBefore["items"].([]any)
	if !ok {
		t.Fatalf("missing items key in to_decide response: %v", docsBefore)
	}
	if len(itemsBefore) != 0 {
		t.Fatalf("expected 0 to_decide items before ready, got %v", itemsBefore)
	}
	fyBefore := getJSON("/api/v3/ui/for-you")
	if decks, _ := fyBefore["decks"].([]any); len(decks) != 0 {
		t.Fatalf("expected 0 for-you decks before ready, got %v", decks)
	}
	if badge, _ := fyBefore["badge"].(float64); int(badge) != 0 {
		t.Fatalf("expected for-you badge=0 before ready, got %v", fyBefore["badge"])
	}

	// Mark deck1 ready in a later timestamp without inserting new blocks.
	readyAt1 := now.Add(2 * time.Hour)
	clk.Set(readyAt1)
	if _, _, _, err := contentRepo.MarkDeckReady(ctx, threadID, deck1ID, agentID, nil, readyAt1); err != nil {
		t.Fatalf("MarkDeckReady deck1: %v", err)
	}

	// Verify MarkDeckReady cleared filed_at, filed_comment, and dismissed_at.
	var gotFiledAt, gotDismissedAt *time.Time
	var gotFiledComment *string
	if err := pool.QueryRow(ctx, `
		SELECT filed_at, filed_comment, dismissed_at
		FROM deck_reads
		WHERE user_id = $1 AND deck_id = $2
	`, userID, deck1ID).Scan(&gotFiledAt, &gotFiledComment, &gotDismissedAt); err != nil {
		t.Fatalf("query deck1 read state: %v", err)
	}
	if gotFiledAt != nil || gotFiledComment != nil || gotDismissedAt != nil {
		t.Fatalf("expected filed_at, filed_comment, dismissed_at to be NULL after MarkDeckReady, got (%v, %v, %v)", gotFiledAt, gotFiledComment, gotDismissedAt)
	}

	// Case 2: Deck already marked ready with ready_at > filed_at while deck_reads.filed_at
	// is still non-NULL and no new block IDs were added after max_block_id.
	var deck2ID, block2ID int64
	readyAt2 := now.Add(3 * time.Hour)
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_at, nature, audience, state, round, ready_at, ready_by)
		VALUES ($1, 'Already Ready After Filed', $2, $3, 'decide', 'human', 'ready', 2, $4, $2) RETURNING id
	`, threadID, agentID, now, readyAt2).Scan(&deck2ID); err != nil {
		t.Fatalf("seed deck2: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, 1, 1, 'text', 'Existing block without new block ID.', 'to_review', 1, $3, $3, $3, $4, $4) RETURNING id
	`, deck2ID, threadID, agentID, now).Scan(&block2ID); err != nil {
		t.Fatalf("seed block2: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at, filed_at, filed_comment)
		VALUES ($1, $2, $3, $4, 999999, 999999, $3, $3, 'decided')
	`, userID, deck2ID, filedAt, block2ID); err != nil {
		t.Fatalf("seed deck2 read: %v", err)
	}

	// Both decks must now appear in GET /api/v3/ui/documents?view=to_decide.
	docsAfter := getJSON("/api/v3/ui/documents?view=to_decide")
	docItems, ok := docsAfter["items"].([]any)
	if !ok {
		t.Fatalf("missing items key in to_decide response: %v", docsAfter)
	}
	docStates := make(map[int64]string, len(docItems))
	for _, raw := range docItems {
		item, _ := raw.(map[string]any)
		idF, _ := item["id"].(float64)
		st, _ := item["state"].(string)
		docStates[int64(idF)] = st
	}
	if _, ok := docStates[deck1ID]; !ok {
		t.Fatalf("expected deck1 (%d) in to_decide documents, got %v", deck1ID, docItems)
	}
	if gotState := docStates[deck2ID]; gotState != "modified" {
		t.Fatalf("expected deck2 (%d) in to_decide documents with state=modified, got %q (all=%v)", deck2ID, gotState, docItems)
	}

	// Both decks must also appear in GET /api/v3/ui/for-you and count in badge.
	fyAfter := getJSON("/api/v3/ui/for-you")
	fyDecks, _ := fyAfter["decks"].([]any)
	fyDeckIDs := make(map[int64]bool, len(fyDecks))
	for _, raw := range fyDecks {
		item, _ := raw.(map[string]any)
		idF, _ := item["id"].(float64)
		fyDeckIDs[int64(idF)] = true
	}
	if !fyDeckIDs[deck1ID] {
		t.Fatalf("expected deck1 (%d) in for-you decks, got %v", deck1ID, fyDecks)
	}
	if !fyDeckIDs[deck2ID] {
		t.Fatalf("expected deck2 (%d) in for-you decks, got %v", deck2ID, fyDecks)
	}
	if badge, _ := fyAfter["badge"].(float64); int(badge) < 2 {
		t.Fatalf("expected for-you badge >= 2, got %v", fyAfter["badge"])
	}
}
