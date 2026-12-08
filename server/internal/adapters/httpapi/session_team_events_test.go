package httpapi

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"agora/server/internal/testpg"
)

// legacyAncestorTeamsSQL is the query publishSessionTeamUIEvent used before agora#79
// (recursion keyed by (session_id, depth), one OR branch), kept to prove the new one
// notifies the same teams.
const legacyAncestorTeamsSQL = `
	WITH RECURSIVE ancestor_sessions(session_id, depth) AS (
		SELECT UNNEST($1::bigint[]), 0
		UNION
		SELECT parent_id, a.depth + 1
		FROM ancestor_sessions a
		JOIN LATERAL (
			SELECT act.requester_session_id AS parent_id
			FROM actions act
			WHERE act.type IN ('agora/host.session.spawn', 'launch', 'spawn')
			  AND act.state IN ('requested', 'in_progress', 'done')
			  AND act.requester_session_id IS NOT NULL
			  AND (
			    act.target_session_id = a.session_id
			    OR (act.result IS NOT NULL AND (act.result->>'session_id') ~ '^[0-9]+$' AND (act.result->>'session_id')::bigint = a.session_id)
			  )
			UNION
			SELECT s.relaunch_of AS parent_id
			FROM sessions s
			WHERE s.id = a.session_id AND s.relaunch_of IS NOT NULL
		) p ON p.parent_id IS NOT NULL
		WHERE a.depth < 16
	)
	SELECT DISTINCT t.team_id
	FROM thread_participants tp
	JOIN threads t ON t.id = tp.thread_id
	WHERE t.state = 'open'
	  AND t.team_id IS NOT NULL
	  AND (
	    tp.session_id IN (SELECT session_id FROM ancestor_sessions)
	    OR (
	      tp.session_id IS NULL
	      AND tp.agent_id IN (SELECT agent_id FROM sessions WHERE id IN (SELECT session_id FROM ancestor_sessions))
	    )
	  )
`

func TestSessionAncestorTeamsMatchLegacyWalk(t *testing.T) {
	pool := testpg.NewDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	one := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
		return id
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
	}

	userID := one(`INSERT INTO users (login, display_name, email, state) VALUES ('lineage', 'Lineage', 'lineage@example.test', 'active') RETURNING id`)
	orgID := one(`INSERT INTO organizations (name) VALUES ('lineage-org') RETURNING id`)
	team := func(name string) int64 {
		return one(`INSERT INTO teams (organization_id, name) VALUES ($1, $2) RETURNING id`, orgID, name)
	}
	t1, t2, t3, t4 := team("t1"), team("t2"), team("t3"), team("t4")
	machineID := one(`INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at) VALUES ('lineage-box', $1, 'machine', FALSE, FALSE, $2) RETURNING id`, userID, now)
	agent := func(name string) int64 {
		return one(`INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at) VALUES ($1, $2, 'claude', 'repo', $3, $3) RETURNING id`, machineID, name, now)
	}
	agentA, agentB := agent("agent-a"), agent("agent-b")
	codes := []string{"aaaab", "aaaac", "aaaad", "aaaae", "aaaaf", "aaaag"}
	var s [6]int64
	for i := range s {
		ag := agentA
		if i == 5 {
			ag = agentB
		}
		s[i] = one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, $2, 'acp', 'poll', $3, $3) RETURNING id`, ag, codes[i], now)
	}

	// Lineage: s4 (idx 3) <- relaunch of s3 (idx 2) <- spawned by s2 (idx 1), recorded in the
	// action result <- spawned by s1 (idx 0), recorded by target_session_id.
	exec(`UPDATE sessions SET relaunch_of = $2 WHERE id = $1`, s[3], s[2])
	exec(`INSERT INTO actions (type, target_session_id, requester_kind, requester_session_id, requester_handle, depth, state)
	      VALUES ('spawn', $1, 'agent', $2, 'a@m', 1, 'done')`, s[1], s[0])
	exec(`INSERT INTO actions (type, target_session_id, requester_kind, requester_session_id, requester_handle, depth, state, result)
	      VALUES ('launch', $1, 'agent', $2, 'a@m', 1, 'done', jsonb_build_object('session_id', $3::bigint))`, s[0], s[1], s[2])
	// A result without a numeric session id must be ignored, not raise.
	exec(`INSERT INTO actions (type, target_session_id, requester_kind, requester_session_id, requester_handle, depth, state, result)
	      VALUES ('launch', $1, 'agent', $2, 'a@m', 1, 'done', '{"session_id": "not-a-number"}'::jsonb)`, s[0], s[1])
	// A cycle: s5 (idx 4) and s6 (idx 5) are relaunches of each other.
	exec(`UPDATE sessions SET relaunch_of = $2 WHERE id = $1`, s[4], s[5])
	exec(`UPDATE sessions SET relaunch_of = $2 WHERE id = $1`, s[5], s[4])

	thread := func(subject string, teamID int64, state string) int64 {
		return one(`INSERT INTO threads (subject, created_by, state, scope, team_id, created_at, last_activity_at)
		            VALUES ($1, $2, $3, 'team', $4, $5, $5) RETURNING id`, subject, agentA, state, teamID, now)
	}
	// t1: the root session participates. t2: agent A participates without a session.
	// t3: agent B without a session. t4: closed thread of the root session (never notified).
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, thread("thread one", t1, "open"), agentA, s[0])
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, NULL, 'member')`, thread("thread two", t2, "open"), agentA)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, NULL, 'member')`, thread("thread three", t3, "open"), agentB)
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, thread("thread four", t4, "closed"), agentA, s[0])

	legacy := func(ids []int64) []int64 {
		t.Helper()
		rows, err := pool.Query(ctx, legacyAncestorTeamsSQL, ids)
		if err != nil {
			t.Fatalf("legacy query: %v", err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan: %v", err)
			}
			out = append(out, id)
		}
		slices.Sort(out)
		return out
	}

	cases := []struct {
		name string
		ids  []int64
		want []int64
	}{
		{"deep lineage through relaunch, result and target", []int64{s[3]}, []int64{t1, t2}},
		{"root session itself", []int64{s[0]}, []int64{t1, t2}},
		{"cycle terminates and reaches the other agent", []int64{s[4]}, []int64{t2, t3}},
		{"several sessions", []int64{s[3], s[5]}, []int64{t1, t2, t3}},
		{"unknown session", []int64{999999}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := teamIDsOfSessionAncestors(ctx, pool, tc.ids)
			if err != nil {
				t.Fatalf("new query: %v", err)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("teams = %v, want %v", got, tc.want)
			}
			if old := legacy(tc.ids); !slices.Equal(got, old) {
				t.Fatalf("teams = %v, legacy query = %v", got, old)
			}
		})
	}

	// With sequential scans disabled the planner must be able to use both new indexes.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("set: %v", err)
	}
	// Only the new indexes can serve the lookups (rolled back with the transaction).
	if _, err := tx.Exec(ctx, `DROP INDEX ix_actions_state`); err != nil {
		t.Fatalf("drop: %v", err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN `+sessionAncestorTeamsSQL, []int64{s[3]})
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan.WriteString(line + "\n")
	}
	rows.Close()
	for _, idx := range []string{"ix_actions_target_session_lineage", "ix_actions_result_session_lineage"} {
		if !strings.Contains(plan.String(), idx) {
			t.Fatalf("plan does not use %s:\n%s", idx, plan.String())
		}
	}
}
