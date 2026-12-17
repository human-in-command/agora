package postgres

// The open-credit-sessions query of the worker repository, kept in its own file
// so worker_repo_credit.go stays under the architecture gate's line cap.

// listOpenCreditSessionsSQL gathers, for one owner, every open non-human session
// with its credit-switch lineage, handoff and termination state, message waits
// and launch origin.
const listOpenCreditSessionsSQL = `

		WITH RECURSIVE switched AS (
		    SELECT h.successor_session_id AS id
		    FROM handoffs h
		    WHERE h.successor_session_id IS NOT NULL
		      AND h.parameters->>'credit_switch' = 'true'
		    UNION
		    SELECT h.successor_session_id
		    FROM handoffs h
		    JOIN switched sw ON sw.id = h.session_id
		    WHERE h.successor_session_id IS NOT NULL
		)
		SELECT s.id, a.id, a.name, a.agent_type, m.id, m.name, m.owner_user_id,
		       s.code, COALESCE(s.role, ''), s.adapter, s.tool_account_id, COALESCE(s.model, ''), COALESCE(s.reasoning, ''),
		       COALESCE(a.repo, ''), COALESCE(s.cwd, ''), COALESCE(s.session_key, ''),
		       s.started_at, s.auto_successor_excluded,
		       own.at, waiting.since, waiting.thread_ids,
		       h.id, COALESCE(h.state, ''),
		       EXISTS (
		           SELECT 1 FROM handoffs hd
		           WHERE hd.session_id = s.id AND hd.state = 'done'
		       ),
		       s.id IN (SELECT id FROM switched),
		       EXISTS (
		           SELECT 1 FROM actions ta
		           WHERE ta.target_session_id = s.id
		             AND ta.type IN ('agora/session.terminate', 'terminate')
		             AND ta.state IN ('requested', 'in_progress')
		       ),
		       (SELECT MAX(ha.abandoned_at) FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       (SELECT MAX(hg.requested_at) FROM handoffs hg
		        WHERE hg.trigger_kind = 'auto'),
		       EXISTS (
		           SELECT 1
		           FROM thread_participants tp1
		           JOIN threads t ON t.id = tp1.thread_id
		           JOIN thread_participants tp2 ON tp2.thread_id = t.id
		           JOIN agents ah ON ah.id = tp2.agent_id
		           WHERE tp1.session_id = s.id
		             AND t.state = 'open'
		             AND ah.agent_type = 'human'
		       ),
		       EXISTS (
		           SELECT 1 FROM actions la
		           WHERE la.target_session_id = s.id
		             AND la.type IN ('agora/host.session.spawn', 'launch')
		       ),
		       (SELECT la.origin_thread_id FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1),
		       COALESCE((SELECT la.parameters->>'brief' FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1), ''),
		       NOT EXISTS (
		           SELECT 1 FROM messages msg
		           WHERE msg.author_session = s.id
		             AND msg.deleted_at IS NULL
		             AND msg.kind <> 'system'
		       )
		       AND NOT EXISTS (
		           SELECT 1 FROM session_metrics sm
		           WHERE sm.session_id = s.id
		             AND COALESCE(sm.tokens_request_count, 0) > 0
		       ),
		       EXISTS (
		           SELECT 1 FROM actions la
		           WHERE la.target_session_id = s.id
		             AND la.type IN ('agora/host.session.spawn', 'launch')
		             AND la.parameters->>'choice' = 'odea'
		             AND (
		                 la.state IN ('requested', 'in_progress')
		                 OR (
		                     la.state = 'done'
		                     AND NOT EXISTS (
		                         SELECT 1 FROM session_metrics sm
		                         WHERE sm.session_id = s.id
		                           AND COALESCE(sm.tokens_request_count, 0) > 0
		                     )
		                 )
		             )
		       )
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN handoffs h ON h.session_id = s.id AND h.state IN ('handoff_note', 'launch')
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS at
		    FROM messages msg
		    WHERE msg.author_session = s.id
		      AND msg.deleted_at IS NULL
		      AND msg.kind <> 'system'
		) own ON TRUE
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS since,
		           ARRAY_AGG(DISTINCT msg.thread_id) FILTER (WHERE tp.session_id = s.id) AS thread_ids
		    FROM thread_participants tp
		    JOIN threads t ON t.id = tp.thread_id
		    JOIN messages msg ON msg.thread_id = t.id
		    WHERE tp.agent_id = a.id
		      AND (tp.session_id IS NULL OR tp.session_id = s.id)
		      AND t.state = 'open'
		      AND msg.created_at > COALESCE(own.at, s.started_at)
		      AND msg.deleted_at IS NULL
		      AND (msg.kind <> 'system' OR msg.event = 'wake')
		      AND (msg.author_session IS NULL OR msg.author_session <> s.id)
		) waiting ON TRUE
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		ORDER BY s.id DESC
	
`
