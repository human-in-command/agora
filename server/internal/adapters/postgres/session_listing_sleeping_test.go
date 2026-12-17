package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
)

// TestSleepingSessionListingPG18 verifies on real PostgreSQL that a sleeping
// session — ended, with a hibernated handoff — keeps its place in the lists:
// the interface's session list and `odea pulse` show it whether its thread is
// open or closed, and the end-without-thread loop takes the one with no open
// thread as a candidate, asleep (#1020).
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

	// seedSleeping stores one sleeping session launched by Odea: ended, then put
	// to sleep, with the spawn action the end-without-thread loop looks for.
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
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state)
			VALUES ('agora/host.session.spawn', $1, 'operator', 'slp@agora', 1, 'done')
		`, sessID); err != nil {
			t.Fatalf("seed spawn action %s: %v", code, err)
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
	if !inList[forgotten] {
		t.Fatalf("a sleeping session must keep its place in the session list, got %v", inList)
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
	if !inPulse[forgotten] {
		t.Fatalf("a sleeping session must keep its place in the pulse, got %v", inPulse)
	}

	// The end-without-thread loop takes the sleeping session with no open thread
	// as a candidate, asleep, and leaves the one an open thread still holds.
	workerRepo := postgres.NewWorkerRepo(pool)
	threadless, err := workerRepo.ListThreadlessSessions(ctx)
	if err != nil {
		t.Fatalf("ListThreadlessSessions: %v", err)
	}
	var forgottenListed, forgottenAsleep, wakeableListed bool
	for _, row := range threadless {
		switch row.SessionID {
		case forgotten:
			forgottenListed = true
			forgottenAsleep = row.Sleeping
		case wakeable:
			wakeableListed = true
		}
	}
	if !forgottenListed {
		t.Fatalf("the sleeping session with no open thread must be a candidate of the end-without-thread loop, got %v", threadless)
	}
	if !forgottenAsleep {
		t.Fatalf("the candidate must carry Sleeping true, got %v", threadless)
	}
	if wakeableListed {
		t.Fatalf("a sleeping session with an open thread must not be a candidate, got %v", threadless)
	}
}
