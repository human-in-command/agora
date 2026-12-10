package httpapi

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"agora/server/internal/testpg"
)

// A reference gets a name only for a session of an owner present in the
// thread, whose agent and machine match; a handed over session goes by the
// name of its successor.
func TestSessionNamesStayWithinTheThread(t *testing.T) {
	pool := testpg.NewDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	one := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
		return id
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	owner := func(login string) (userID, agentID int64) {
		userID = one(`INSERT INTO users (login, display_name, email, state) VALUES ($1, $1, $1 || '@example.test', 'active') RETURNING id`, login)
		machineID := one(`INSERT INTO machines (name, owner_user_id, kind, created_at) VALUES ($1 || '-box', $2, 'machine', $3) RETURNING id`, login, userID, now)
		agentID = one(`INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at) VALUES ($1, 'app-claude', 'claude', 'repo', $2, $2) RETURNING id`, machineID, now)
		return userID, agentID
	}
	session := func(agentID int64, code string, role any) int64 {
		return one(`INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, $2, $3, 'acp', 'poll', $4, $4) RETURNING id`, agentID, code, role, now)
	}
	mineUser, mineAgent := owner("mine")
	_, otherAgent := owner("other")
	old := session(mineAgent, "aaaab", nil)
	successor := session(mineAgent, "aaaac", "Night watch")
	session(otherAgent, "aaaad", "Elsewhere")
	one(`INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, successor_session_id, handoff_note, requested_at, done_at)
	     VALUES ($1, $2, 'done', 'agent', 'a@m', $3, $4, 'note', $5, $5) RETURNING id`, old, mineAgent, mineUser, successor, now)
	threadID := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id, created_at, last_activity_at)
	                 VALUES ('thread one', $1, 'open', 'personal', $2, $3, $3) RETURNING id`, mineAgent, mineUser, now)
	one(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member') RETURNING id`, threadID, mineAgent, successor)

	rt := &Router{deps: Dependencies{DB: pool, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	got := rt.sessionNames(ctx, threadID, map[string]string{
		"app-claude@mine-box#aaaab":  "aaaab",
		"app-claude@mine-box#aaaac":  "aaaac",
		"app-claude@other-box#aaaad": "aaaad",
		"app-claude@mine-box#aaaad":  "aaaad",
		"someone@mine-box#aaaac":     "aaaac",
	})
	want := map[string]string{
		"app-claude@mine-box#aaaab": "Night watch",
		"app-claude@mine-box#aaaac": "Night watch",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}
