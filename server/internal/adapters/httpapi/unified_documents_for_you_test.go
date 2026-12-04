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
