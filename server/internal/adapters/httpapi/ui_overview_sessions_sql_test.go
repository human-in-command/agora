package httpapi

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"agora/server/internal/testpg"
)

// legacyUIOverviewSessionsSQL is the sessions query of GET /ui/overview before agora#84
// (correlated EXISTS on messages for every session row), kept to prove the new query
// returns the same rows.
func legacyUIOverviewSessionsSQL() string {
	return `
			SELECT s.id, a.id, m.id, COALESCE(m.owner_user_id, 0), COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
			       s.code, COALESCE(s.role, ''),
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       a.name,
			       ` + sessionRepoSQLExpr("'aucun'") + `, a.agent_type, s.started_at, s.ended_at, s.last_seen_at,
			       s.wake_mode, s.model, s.reasoning, s.delivery_blocked,
			       COALESCE(sd.deliverer, s.deliverer), s.deliverer_at, COALESCE(sd.heartbeat_at, s.deliverer_at),
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
			       s.relaunch_of, m.name, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, ''),
			       FALSE, NULL::timestamptz
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
			LEFT JOIN users ou ON ou.id = m.owner_user_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE (
			    (s.ended_at IS NULL AND (
			        s.last_seen_at >= $3
			        OR COALESCE(sd.heartbeat_at, s.deliverer_at) >= $3
			        OR EXISTS (
			            SELECT 1 FROM messages msg
			            WHERE msg.author_session = s.id
			              AND msg.kind <> 'system'
			              AND msg.deleted_at IS NULL
			              AND msg.archived_at IS NULL
			              AND ($5::boolean OR msg.created_at >= $4)
			        )
			    ))
			    OR (s.ended_at IS NOT NULL AND EXISTS (
			        SELECT 1 FROM messages msg
			        WHERE msg.author_session = s.id
			          AND msg.kind <> 'system'
			          AND msg.deleted_at IS NULL
			          AND msg.archived_at IS NULL
			          AND ($5::boolean OR msg.created_at >= $4)
			    ))
			  )
			  AND (
			    m.owner_user_id = $1
			    OR EXISTS (
			      SELECT 1
			      FROM thread_participants tp
			      JOIN threads t ON t.id = tp.thread_id
			      WHERE tp.session_id = s.id
			        AND (t.state = 'open' OR $5::boolean OR t.last_activity_at >= $4)
			        AND ` + userSeesThreadSQL("t", "$1") + `
			    )
			    OR EXISTS (
			      SELECT 1
			      FROM availabilities av
			      JOIN teams team ON team.id = av.team_id
			      JOIN team_members tm ON tm.team_id = team.id AND tm.user_id = $1
			      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			      WHERE av.liaison_session_id = s.id
			        AND av.revoked_at IS NULL
			        AND (av.expires_at IS NULL OR av.expires_at > $2)
			        AND COALESCE(mb.role, 'member') <> 'guest'
			    )
			  )
			ORDER BY s.id ASC
`
}

func TestUIOverviewSessionsSQLMatchesLegacy(t *testing.T) {
	pool := testpg.NewDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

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

	me := one(`INSERT INTO users (login, display_name, email, state) VALUES ('me-user', 'Me', 'me@example.test', 'active') RETURNING id`)
	other := one(`INSERT INTO users (login, display_name, email, state) VALUES ('other-user', 'Other', 'other@example.test', 'active') RETURNING id`)
	myMachine := one(`INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at) VALUES ('my-box', $1, 'machine', FALSE, FALSE, $2) RETURNING id`, me, now)
	theirMachine := one(`INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at) VALUES ('their-box', $1, 'machine', FALSE, FALSE, $2) RETURNING id`, other, now)
	agent := func(machine int64, name string) int64 {
		return one(`INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at) VALUES ($1, $2, 'claude', 'repo', $3, $3) RETURNING id`, machine, name, now)
	}
	myAgent, theirAgent := agent(myMachine, "my-agent"), agent(theirMachine, "their-agent")
	session := func(code string, agentID int64, lastSeen time.Time, ended bool) int64 {
		id := one(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at) VALUES ($1, $2, 'acp', 'poll', $3, $4) RETURNING id`, agentID, code, now.Add(-48*time.Hour), lastSeen)
		if ended {
			exec(`UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, id, now.Add(-2*time.Hour))
		}
		return id
	}
	old := now.Add(-5 * time.Hour)
	sOpenFresh := session("cccca", myAgent, now, false)
	sOpenOld := session("cccce", myAgent, old, false)
	sOpenOldMsg := session("ccccf", myAgent, old, false)
	sEndedMsg := session("ccccg", myAgent, old, true)
	sEndedNoMsg := session("ccccj", myAgent, old, true)
	sEndedFresh := session("ccccm", myAgent, now, true)
	sOpenOutOfWindow := session("ccccn", myAgent, old, false)
	sOpenDeletedMsg := session("ccccp", myAgent, old, false)
	sForeign := session("ccccq", theirAgent, now, false)
	sForeignShared := session("ccccr", theirAgent, now, false)

	thread := one(`INSERT INTO threads (subject, created_by, state, scope, owner_user_id, created_at, last_activity_at)
	               VALUES ('overview thread', $1, 'open', 'personal', $2, $3, $3) RETURNING id`, myAgent, me, now)
	message := func(sessionID, agentID int64, created time.Time, deleted bool) {
		id := one(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		           VALUES ($1, $2, 'message', $3, $4, 'hello', $5) RETURNING id`, thread, me, agentID, sessionID, created)
		if deleted {
			exec(`UPDATE messages SET deleted_at = $2, deleted_reason = 'test' WHERE id = $1`, id, created)
		}
	}
	message(sOpenOldMsg, myAgent, now.Add(-time.Hour), false)
	message(sEndedMsg, myAgent, now.Add(-time.Hour), false)
	message(sOpenOutOfWindow, myAgent, now.Add(-10*time.Hour), false)
	message(sOpenDeletedMsg, myAgent, now.Add(-time.Hour), true)
	// A foreign session is visible when it participates in a thread the user sees.
	exec(`INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`, thread, theirAgent, sForeignShared)
	exec(`INSERT INTO session_metrics (session_id, context_used, context_max, nature, metric_state, measured_at) VALUES ($1, 1000, 200000, 'fill', 'ok', $2)`, sOpenFresh, now)

	query := func(sql string, allTime bool) [][]any {
		t.Helper()
		rows, err := pool.Query(ctx, sql, me, now, now.Add(-30*time.Minute), now.Add(-3*time.Hour), allTime)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		defer rows.Close()
		var out [][]any
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				t.Fatalf("values: %v", err)
			}
			out = append(out, vals)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("rows: %v", err)
		}
		return out
	}
	ids := func(rows [][]any) []int64 {
		var out []int64
		for _, r := range rows {
			out = append(out, r[0].(int64))
		}
		return out
	}

	for _, tc := range []struct {
		name    string
		allTime bool
		want    []int64
	}{
		{"window", false, []int64{sOpenFresh, sOpenOldMsg, sEndedMsg, sForeignShared}},
		{"all time", true, []int64{sOpenFresh, sOpenOldMsg, sEndedMsg, sOpenOutOfWindow, sForeignShared}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := query(uiOverviewSessionsSQL(), tc.allTime)
			want := query(legacyUIOverviewSessionsSQL(), tc.allTime)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("rows differ from the legacy query\n new:    %v\n legacy: %v", got, want)
			}
			gotIDs := ids(got)
			slices.Sort(gotIDs)
			wantIDs := slices.Clone(tc.want)
			slices.Sort(wantIDs)
			if !slices.Equal(gotIDs, wantIDs) {
				t.Fatalf("session ids = %v, want %v (excluded on purpose: %v)", gotIDs, wantIDs,
					[]int64{sOpenOld, sEndedNoMsg, sEndedFresh, sOpenDeletedMsg, sForeign})
			}
		})
	}
}
