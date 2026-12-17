package httpapi

import "agora/server/internal/sqllisting"

// uiOverviewSessionsSQL lists the sessions the Network overview shows: open sessions alive
// or active in the window, ended sessions that spoke in the window, restricted to what the
// user may see. A sleeping session is listed there by the same rule as in the sessions list
// and `odea pulse` (sqllisting.SessionListed): only while an open thread could wake it. Parameters: $1 user id, $2 now, $3 presence cut, $4 window start,
// $5 all time.
//
// Shape (agora#84): the sessions that authored a message in the window are computed once,
// by an index scan on messages, instead of re-evaluating a correlated EXISTS for every
// session row; the visibility filter runs on the cheap columns only (sessions, agents,
// machines, deliverers); the wide joins (users, metrics) are applied to the sessions that
// survive it.
func uiOverviewSessionsSQL() string {
	return `
		WITH message_sessions AS (
			SELECT DISTINCT msg.author_session AS session_id
			FROM messages msg
			WHERE msg.author_session IS NOT NULL
			  AND msg.kind <> 'system'
			  AND msg.deleted_at IS NULL
			  AND msg.archived_at IS NULL
			  AND ($5::boolean OR msg.created_at >= $4)
		),
		visible_sessions AS (
			SELECT s.id
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN LATERAL (
			    SELECT h.state FROM handoffs h
			    WHERE h.session_id = s.id AND h.state = 'hibernated'
			    ORDER BY h.id DESC LIMIT 1
			) hh ON TRUE
			WHERE ` + sqllisting.SessionListed("hh.state", `(
			    s.id IN (SELECT session_id FROM message_sessions)
			    OR (s.ended_at IS NULL AND (
			        s.last_seen_at >= $3
			        OR COALESCE(sd.heartbeat_at, s.deliverer_at) >= $3
			    ))
			  )`) + `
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
		)
		SELECT s.id, a.id, m.id, COALESCE(m.owner_user_id, 0), COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
		       s.code, COALESCE(s.role, ''),
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
		       a.name,
		       ` + sessionRepoSQLExpr("'aucun'") + `, a.agent_type, s.started_at, s.ended_at, s.last_seen_at,
		       s.wake_mode, s.model, s.reasoning, s.delivery_blocked,
		       COALESCE(sd.deliverer, s.deliverer), s.deliverer_at, COALESCE(sd.heartbeat_at, s.deliverer_at),
		       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
		       s.relaunch_of, m.name, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, ''),
		       (hib.id IS NOT NULL), hib.hibernated_at
		FROM visible_sessions v
		JOIN sessions s ON s.id = v.id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		LEFT JOIN users ou ON ou.id = m.owner_user_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		LEFT JOIN LATERAL (
		    SELECT h.id, h.deposited_at AS hibernated_at FROM handoffs h
		    WHERE h.session_id = s.id AND h.state = 'hibernated'
		    ORDER BY h.id DESC LIMIT 1
		) hib ON true
		ORDER BY s.id ASC
	`
}
