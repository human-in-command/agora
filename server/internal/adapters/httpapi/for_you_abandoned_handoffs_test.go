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
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

func TestUIForYouAbandonedHandoffsFiltering(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test",
		Logger:  logger,
		Clock:   clk,
		DB:      pool,
		Auth:    authSvc,
		UI:      uiSvc,
	})

	var userID, machineID, agentID, sessionDoneID, sessionUnseenAbandID, sessionSeenAbandID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('operator', 'Operator', 'operator@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	rawTok := "tok-for-you-abandoned-handoffs-test"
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
		VALUES ($1, 'ai', 'worker', 'agora', NULL, $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	seedSession := func(code string) int64 {
		var sid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, role, started_at, last_seen_at)
			VALUES ($1, $2, 'claude', 'push', 'Worker', $3, $3) RETURNING id
		`, agentID, code, now).Scan(&sid); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return sid
	}
	sessionDoneID = seedSession("dn001")
	sessionUnseenAbandID = seedSession("ab001")
	sessionSeenAbandID = seedSession("ab002")

	var doneHandoffID, unseenAbandID, seenAbandID int64
	// 1. Completed handoff (state='done', seen_at IS NULL) -> MUST be excluded.
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, handoff_note, trigger_kind, requested_at, done_at
		) VALUES ($1, $2, 'done', 'operator', 'operator@agora', $3, 'completed cleanly', 'auto', $4, $5)
		RETURNING id
	`, sessionDoneID, agentID, userID, now.Add(-20*time.Minute), now.Add(-18*time.Minute)).Scan(&doneHandoffID); err != nil {
		t.Fatalf("seed done handoff: %v", err)
	}

	// 2. Unseen abandoned handoff (state='abandoned', abandoned_at IS NOT NULL, seen_at IS NULL) -> MUST be included.
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, trigger_kind, reason, requested_at, abandoned_at
		) VALUES ($1, $2, 'abandoned', 'operator', 'operator@agora', $3, 'hibernate', 'timeout', $4, $5)
		RETURNING id
	`, sessionUnseenAbandID, agentID, userID, now.Add(-15*time.Minute), now.Add(-10*time.Minute)).Scan(&unseenAbandID); err != nil {
		t.Fatalf("seed unseen abandoned handoff: %v", err)
	}

	// 3. Seen abandoned handoff (state='abandoned', abandoned_at IS NOT NULL, seen_at IS NOT NULL) -> MUST be excluded.
	if err := pool.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, trigger_kind, reason, requested_at, abandoned_at, seen_at
		) VALUES ($1, $2, 'abandoned', 'operator', 'operator@agora', $3, 'manual', 'cancelled', $4, $5, $6)
		RETURNING id
	`, sessionSeenAbandID, agentID, userID, now.Add(-30*time.Minute), now.Add(-25*time.Minute), now.Add(-5*time.Minute)).Scan(&seenAbandID); err != nil {
		t.Fatalf("seed seen abandoned handoff: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/for-you", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Cookie", "odea_interface="+rawTok)
	req.Header.Set("X-Agora-Interface", "1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/for-you status=%d body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		Badge             int `json:"badge"`
		AbandonedHandoffs []struct {
			ID          int64   `json:"id"`
			State       string  `json:"state"`
			AbandonedAt *string `json:"abandoned_at"`
			TriggerKind string  `json:"trigger_kind"`
		} `json:"abandoned_handoffs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode for-you response: %v", err)
	}

	if len(payload.AbandonedHandoffs) != 1 {
		t.Fatalf("abandoned_handoffs len = %d, want 1 (done=%d, unseen=%d, seen=%d, got=%+v)",
			len(payload.AbandonedHandoffs), doneHandoffID, unseenAbandID, seenAbandID, payload.AbandonedHandoffs)
	}
	if payload.AbandonedHandoffs[0].ID != unseenAbandID {
		t.Fatalf("abandoned_handoffs[0].id = %d, want unseen abandoned id %d",
			payload.AbandonedHandoffs[0].ID, unseenAbandID)
	}
	if payload.AbandonedHandoffs[0].State != "abandoned" || payload.AbandonedHandoffs[0].AbandonedAt == nil {
		t.Fatalf("abandoned_handoffs[0] = %+v, want state=abandoned with non-nil abandoned_at",
			payload.AbandonedHandoffs[0])
	}
	if payload.AbandonedHandoffs[0].TriggerKind != "hibernate" {
		t.Fatalf("abandoned_handoffs[0].trigger_kind = %q, want \"hibernate\"", payload.AbandonedHandoffs[0].TriggerKind)
	}
	if payload.Badge != 1 {
		t.Fatalf("badge = %d, want 1 (only the unseen abandoned handoff)", payload.Badge)
	}
}
