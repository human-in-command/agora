package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
)

// TestSleepingSessionListingPG18 verifies on real PostgreSQL that a sleeping
// session — ended, with a hibernated handoff — is listed only while an open,
// unarchived thread could still wake it. The rule is one predicate shared by the
// interface's session list and by `odea pulse` (#1000). Nothing is deleted: the
// session is still there, it only stops appearing.
func TestSleepingSessionListingPG18(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	var ownerID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('slpown', 'Sleeping Owner', 'slpown@example.test', TRUE, $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, created_at)
		VALUES ($1, 'slp-host', 'machine', $2) RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'slp-worker', 'example/repo', $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	// seedSleeping stores one sleeping session: ended, then put to sleep.
	seedSleeping := func(code string) int64 {
		t.Helper()
		var sessID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
			VALUES ($1, $2, 'claude-code', 'poll', $3, $3, $3, 'detached')
			RETURNING id
		`, agentID, code, now).Scan(&sessID); err != nil {
			t.Fatalf("seed sleeping session %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, handoff_note, reason, requested_at, deposited_at, trigger_kind)
			VALUES ($1, $2, 'hibernated', 'operator', 'slp@agora', $3, 'Preserved state.', 'warm hibernate', $4, $4, 'hibernate')
		`, sessID, agentID, ownerID, now); err != nil {
			t.Fatalf("seed hibernated handoff %s: %v", code, err)
		}
		return sessID
	}

	wakeable := seedSleeping("slp11")
	forgotten := seedSleeping("slp12")

	// One open thread holds the first session, and nothing holds the second.
	var openThreadID, closedThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, scope, owner_user_id, last_activity_at)
		VALUES ('Still open, can wake it', $1, $2, $3, 'open', 'personal', $4, $3) RETURNING id
	`, agentID, wakeable, now, ownerID).Scan(&openThreadID); err != nil {
		t.Fatalf("seed open thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, scope, owner_user_id, last_activity_at)
		VALUES ('Closed, cannot wake it', $1, $2, $3, 'closed', 'personal', $4, $3) RETURNING id
	`, agentID, forgotten, now, ownerID).Scan(&closedThreadID); err != nil {
		t.Fatalf("seed closed thread: %v", err)
	}
	for _, p := range []struct {
		threadID int64
		sessID   int64
	}{{openThreadID, wakeable}, {closedThreadID, forgotten}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4)
		`, p.threadID, agentID, p.sessID, now); err != nil {
			t.Fatalf("seed participant: %v", err)
		}
	}

	repo := postgres.NewSessionRepo(pool)

	listed, err := repo.ListUISessions(ctx, ownerID)
	if err != nil {
		t.Fatalf("ListUISessions: %v", err)
	}
	inList := map[int64]bool{}
	for _, row := range listed {
		inList[row.ID] = true
	}
	if !inList[wakeable] {
		t.Fatalf("sleeping session with an open thread must stay in the session list, got %v", inList)
	}
	if inList[forgotten] {
		t.Fatalf("sleeping session with no open thread must leave the session list, got %v", inList)
	}

	pulse, err := repo.ListPulseOpenSessions(ctx, []int64{agentID}, false, ownerID)
	if err != nil {
		t.Fatalf("ListPulseOpenSessions: %v", err)
	}
	inPulse := map[int64]bool{}
	for _, row := range pulse {
		inPulse[row.SessionID] = true
	}
	if !inPulse[wakeable] {
		t.Fatalf("sleeping session with an open thread must stay in the pulse, got %v", inPulse)
	}
	if inPulse[forgotten] {
		t.Fatalf("sleeping session with no open thread must leave the pulse, got %v", inPulse)
	}

	// Reopening a thread lists the forgotten one again: nothing was deleted.
	if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'open' WHERE id = $1`, closedThreadID); err != nil {
		t.Fatalf("reopen thread: %v", err)
	}
	relisted, err := repo.ListUISessions(ctx, ownerID)
	if err != nil {
		t.Fatalf("ListUISessions after reopen: %v", err)
	}
	back := false
	for _, row := range relisted {
		back = back || row.ID == forgotten
	}
	if !back {
		t.Fatalf("a reopened thread must list the sleeping session again")
	}
}
