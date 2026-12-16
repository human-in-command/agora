package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// TestHandoffContextEnrichmentPG17 verifies on real PostgreSQL that
// ListAliveSpawnedSessions reports the live code, state and primary thread of
// each spawned child session, and that BuildSessionThreadInventory collects
// the open human decision cards of a taken-over thread.
func TestHandoffContextEnrichmentPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orchRepo := postgres.NewOrchestrationRepo(pool)
	now := time.Now().UTC().Truncate(time.Second)

	var ownerID, machineID, agentID, humanAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('hctx', 'Handoff Ctx', 'hctx@example.test', TRUE, $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, created_at)
		VALUES ($1, 'hctx-host', 'machine', $2) RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'gemini', 'hctx-worker', 'example/repo', $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'alice', '', $2, $3, $3) RETURNING id
	`, machineID, ownerID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}

	var parentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'par01', 'gemini', 'push', $2, $2) RETURNING id
	`, agentID, now.Add(-2*time.Hour)).Scan(&parentID); err != nil {
		t.Fatalf("seed parent session: %v", err)
	}

	// endTime returns a past end timestamp for children that must look ended.
	endTime := func(ended bool, ref time.Time) *time.Time {
		if !ended {
			return nil
		}
		t := ref.Add(-30 * time.Minute)
		return &t
	}
	fmtRole := func(role string) string {
		return `{"role":"` + role + `"}`
	}

	// seedChild inserts one live child session and its spawn action by the
	// parent; deliverer controls the idle/unreachable split.
	seedChild := func(code, deliverer string, endsSession bool) (sessID, actID int64) {
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, deliverer, ended_at)
			VALUES ($1, $2, 'gemini', 'push', $3, $3, NULLIF($4, ''), $5) RETURNING id
		`, agentID, code, now.Add(-1*time.Hour), deliverer, endTime(endsSession, now)).Scan(&sessID); err != nil {
			t.Fatalf("seed child %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_session_id, requester_handle,
				depth, state, parameters, requested_at)
			VALUES ('agora/host.session.spawn', $1, 'agent', $2, 'hctx-worker@hctx-host', 1, 'done', $3::jsonb, $4)
			RETURNING id
		`, sessID, parentID, fmtRole(code), now.Add(-1*time.Hour)).Scan(&actID); err != nil {
			t.Fatalf("seed spawn action %s: %v", code, err)
		}
		return sessID, actID
	}

	// Child scenarios.
	idleSess, idleAct := seedChild("idle1", "connector", false)
	_, unreachableAct := seedChild("unrch", "", false)
	workingSess, workingAct := seedChild("work1", "connector", false)
	hibSess, hibAct := seedChild("hibe1", "connector", false)

	if _, err := pool.Exec(ctx, `
		INSERT INTO ephemeral_session_presence (session_id, last_seen_at, in_turn, expires_at)
		VALUES ($1, $2, TRUE, $3)
	`, workingSess, now, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("seed presence: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle,
			owner_user_id, handoff_note, reason, requested_at, deposited_at, trigger_kind)
		VALUES ($1, $2, 'hibernated', 'operator', 'hctx@agora', $3, 'Preserved state.', 'warm hibernate', $4, $4, 'hibernate')
	`, hibSess, agentID, ownerID, now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("seed hibernated handoff: %v", err)
	}

	// One open thread participated by every child; the idle child gets a second
	// older thread to prove the most recently active one is chosen.
	var threadID, olderThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, scope, owner_user_id, last_activity_at)
		VALUES ('Hctx live thread', $1, $2, $3, 'open', 'personal', $4, $5) RETURNING id
	`, agentID, idleSess, now.Add(-1*time.Hour), ownerID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed live thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, scope, owner_user_id, last_activity_at)
		VALUES ('Hctx older thread', $1, $2, $3, 'open', 'personal', $4, $5) RETURNING id
	`, agentID, idleSess, now.Add(-2*time.Hour), ownerID, now.Add(-90*time.Minute)).Scan(&olderThreadID); err != nil {
		t.Fatalf("seed older thread: %v", err)
	}
	for _, tid := range []int64{threadID, olderThreadID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, tid, agentID, idleSess, now.Add(-1*time.Hour), humanAgentID); err != nil {
			t.Fatalf("seed participants: %v", err)
		}
	}

	launched, err := orchRepo.ListAliveSpawnedSessions(ctx, parentID)
	if err != nil {
		t.Fatalf("ListAliveSpawnedSessions: %v", err)
	}
	byAction := map[int64]domain.HandoffLaunchedSession{}
	for _, l := range launched {
		byAction[l.ActionID] = l
	}
	assertChild := func(actID int64, wantState string) domain.HandoffLaunchedSession {
		t.Helper()
		l, ok := byAction[actID]
		if !ok {
			t.Fatalf("child action %d missing from launched list", actID)
		}
		if l.State != wantState {
			t.Fatalf("child action %d state=%q, want %q", actID, l.State, wantState)
		}
		return l
	}
	if l := assertChild(idleAct, "idle"); l.Code != "idle1" || l.PrimaryThreadID == nil || *l.PrimaryThreadID != threadID {
		t.Fatalf("idle child wrong live details: %+v", l)
	}
	if l := assertChild(unreachableAct, "unreachable"); l.Code != "unrch" {
		t.Fatalf("unreachable child wrong code: %+v", l)
	}
	assertChild(workingAct, "working")
	assertChild(hibAct, "hibernated")

	// Decision cards on the live thread: one open, one answered, one withdrawn.
	seedCard := func(content string, answered, withdrawn bool) {
		var msgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'request', $3, $4, $5, $6) RETURNING id
		`, threadID, ownerID, agentID, idleSess, content, now.Add(-20*time.Minute)).Scan(&msgID); err != nil {
			t.Fatalf("seed card message %q: %v", content, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO request_statuses (message_id, agent_id)
			VALUES ($1, $2)
		`, msgID, humanAgentID); err != nil {
			t.Fatalf("seed card request_statuses: %v", err)
		}
		if answered {
			if _, err := pool.Exec(ctx, `UPDATE messages SET answered_at = $2 WHERE id = $1`, msgID, now); err != nil {
				t.Fatalf("answer card: %v", err)
			}
		}
		if withdrawn {
			if _, err := pool.Exec(ctx, `
				UPDATE messages SET withdrawn_at = $2, withdrawn_by = $3 WHERE id = $1
			`, msgID, now, humanAgentID); err != nil {
				t.Fatalf("withdraw card: %v", err)
			}
		}
	}
	seedCard("Should we ship the release tonight?", false, false)
	seedCard("Already answered question", true, false)
	seedCard("Withdrawn question", false, true)

	inventory, err := orchRepo.BuildSessionThreadInventory(ctx, idleSess, agentID, now)
	if err != nil {
		t.Fatalf("BuildSessionThreadInventory: %v", err)
	}
	var openCards []domain.HandoffCardSummary
	for _, inv := range inventory {
		if inv.ID == threadID {
			openCards = inv.OpenCards
		}
	}
	if len(openCards) != 1 {
		t.Fatalf("expected exactly 1 open card, got %+v", openCards)
	}
	card := openCards[0]
	if card.To != "alice@hctx-host" || card.DateLabel == "" || card.PromptExcerpt != "Should we ship the release tonight?" {
		t.Fatalf("unexpected card summary: %+v", card)
	}
}
