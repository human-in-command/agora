package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"odea/server/db/migrations"
	"odea/server/internal/adapters/postgres"
	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func TestResumeClosedSessionByKeyEndReasonsPG(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var userID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('res-u', 'Res', 'res-u@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'res-m', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	sessRepo := postgres.NewSessionRepo(pool)
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	for i, reason := range domain.ResumableClosedEndReasons() {
		key := fmt.Sprintf("key-res-%d", i)
		var oldID, newID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
			VALUES ($1, $2, $3, 'gemini', 'poll', $4, $4, $4, $5) RETURNING id
		`, agentID, fmt.Sprintf("o%04d", i), key, now, string(reason)).Scan(&oldID); err != nil {
			t.Fatalf("seed old %s: %v", reason, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at)
			VALUES ($1, $2, $3, 'gemini', 'poll', $4, $4) RETURNING id
		`, agentID, fmt.Sprintf("n%04d", i), key, now).Scan(&newID); err != nil {
			t.Fatalf("seed new %s: %v", reason, err)
		}
		prev, err := sessRepo.ResumeClosedSessionByKey(ctx, agentID, key, newID, now)
		if err != nil {
			t.Fatalf("ResumeClosedSessionByKey(%s): %v", reason, err)
		}
		if prev == nil || prev.ID != oldID {
			t.Fatalf("ResumeClosedSessionByKey(%s) = %v, want %d", reason, prev, oldID)
		}
	}

	var restOldID, restNewID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'rst01', 'key-restarted', 'gemini', 'poll', $2, $2, $2, 'restarted') RETURNING id
	`, agentID, now).Scan(&restOldID); err != nil {
		t.Fatalf("seed restarted: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, session_key, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'rst02', 'key-restarted', 'gemini', 'poll', $2, $2) RETURNING id
	`, agentID, now).Scan(&restNewID); err != nil {
		t.Fatalf("seed new restarted: %v", err)
	}
	prev, err := sessRepo.ResumeClosedSessionByKey(ctx, agentID, "key-restarted", restNewID, now)
	if err != nil {
		t.Fatalf("ResumeClosedSessionByKey(restarted): %v", err)
	}
	if prev != nil {
		t.Fatalf("ResumeClosedSessionByKey(restarted) = %v, want nil (refused)", prev)
	}
}

func TestDeleteObservedEndAndEndSleepingSessionPG(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var userID, machineID, agentID, peerAgentID, threadID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('del-u', 'Del', 'del-u@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'del-m', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'peer', 'demo') RETURNING id`, machineID).Scan(&peerAgentID); err != nil {
		t.Fatalf("seed peer agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO threads (owner_user_id, subject, state, created_by, scope) VALUES ($1, 'Close test', 'open', $2, 'personal') RETURNING id`, userID, peerAgentID).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	txMgr := postgres.NewTxManager(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessSvc := app.NewSessionService(txMgr, sessRepo, nil, fixedClock{now: now}, "test")
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, nil, nil, fixedClock{now: now})
	actor := domain.Actor{Kind: domain.ActorMachine, UserID: userID, MachineID: machineID, MachineName: "del-m"}

	var peerSessID, sessLeftID, sessStopID, sessHibID int64
	if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'peer1', 'gemini', 'poll', $2, $2) RETURNING id`, peerAgentID, now).Scan(&peerSessID); err != nil {
		t.Fatalf("seed peer session: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'left1', 'gemini', 'poll', $2, $2) RETURNING id`, agentID, now).Scan(&sessLeftID); err != nil {
		t.Fatalf("seed left1 session: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, 'stop1', 'gemini', 'poll', $2, $2) RETURNING id`, agentID, now).Scan(&sessStopID); err != nil {
		t.Fatalf("seed stop1 session: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason) VALUES ($1, 'hib01', 'gemini', 'poll', $2, $2, $2, 'hibernated') RETURNING id`, agentID, now).Scan(&sessHibID); err != nil {
		t.Fatalf("seed hib01 session: %v", err)
	}

	for _, s := range []struct{ a, s int64 }{{peerAgentID, peerSessID}, {agentID, sessLeftID}, {agentID, sessStopID}, {agentID, sessHibID}} {
		if _, err := pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at) VALUES ($1, $2, $3, 'member', $4)`, threadID, s.a, s.s, now); err != nil {
			t.Fatalf("seed participant: %v", err)
		}
	}

	// 1. Finished terminate action is ignored -> session_left, thread cleaned up, removed message carries code without parentheses.
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at, finished_at)
		VALUES ('odea/session.terminate', $1, 'operator', 'Odea', 1, 'done', '{"end_reason":"stop_requested"}'::jsonb, $2, $2)
	`, sessLeftID, now); err != nil {
		t.Fatalf("seed done terminate: %v", err)
	}
	closedLeft, err := sessSvc.CloseSession(ctx, actor, sessLeftID, "detached")
	if err != nil {
		t.Fatalf("CloseSession(sessLeftID): %v", err)
	}
	if closedLeft.EndReason != apiv3.SessionEndSessionLeft {
		t.Fatalf("sessLeftID EndReason = %q, want session_left", closedLeft.EndReason)
	}
	var content string
	var evRaw []byte
	if err := pool.QueryRow(ctx, `
		SELECT content, event_data FROM messages WHERE thread_id = $1 AND event = 'removed' ORDER BY id DESC LIMIT 1
	`, threadID).Scan(&content, &evRaw); err != nil {
		t.Fatalf("query removed message: %v", err)
	}
	if strings.Contains(content, "(") || strings.Contains(content, "session_left") {
		t.Fatalf("removed message content %q must not contain raw code or parentheses", content)
	}
	var ev map[string]any
	if err := json.Unmarshal(evRaw, &ev); err != nil {
		t.Fatalf("unmarshal event_data: %v", err)
	}
	if ev["end_reason"] != string(apiv3.SessionEndSessionLeft) {
		t.Fatalf("event_data end_reason = %v, want session_left", ev["end_reason"])
	}

	// 2. Open terminate action wins over observed departure.
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
		VALUES ('odea/session.terminate', $1, 'operator', 'Odea', 1, 'in_progress', '{"end_reason":"stop_requested"}'::jsonb, $2)
	`, sessStopID, now); err != nil {
		t.Fatalf("seed open terminate: %v", err)
	}
	closedStop, err := sessSvc.CloseSession(ctx, actor, sessStopID, "")
	if err != nil {
		t.Fatalf("CloseSession(sessStopID): %v", err)
	}
	if closedStop.EndReason != apiv3.SessionEndStopRequested {
		t.Fatalf("sessStopID EndReason = %q, want stop_requested", closedStop.EndReason)
	}

	// 3. EndSleepingSession replaces hibernated with stop_requested and leaves abandoned handoff readable.
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, handoff_note, trigger_kind, deposited_at)
		VALUES ($1, $2, 'hibernated', 'operator', 'Odea', $3, 'Warm note', 'hibernate', $4)
	`, sessHibID, agentID, userID, now); err != nil {
		t.Fatalf("seed hibernated handoff: %v", err)
	}
	moved, err := orchSvc.EndSleepingSession(ctx, sessHibID, "no longer needed", now)
	if err != nil || !moved {
		t.Fatalf("EndSleepingSession = (moved=%v, err=%v), want (true, nil)", moved, err)
	}
	var hibEndReason string
	if err := pool.QueryRow(ctx, `SELECT end_reason FROM sessions WHERE id = $1`, sessHibID).Scan(&hibEndReason); err != nil {
		t.Fatalf("query sessHibID end_reason: %v", err)
	}
	if hibEndReason != string(apiv3.SessionEndStopRequested) {
		t.Fatalf("hibernated session end_reason = %q, want stop_requested", hibEndReason)
	}
	var hState, hTrigger string
	if err := pool.QueryRow(ctx, `SELECT state, trigger_kind FROM handoffs WHERE session_id = $1`, sessHibID).Scan(&hState, &hTrigger); err != nil {
		t.Fatalf("query handoff: %v", err)
	}
	if hState != "abandoned" || hTrigger != "hibernate" {
		t.Fatalf("handoff = (%q, %q), want (abandoned, hibernate)", hState, hTrigger)
	}
}
