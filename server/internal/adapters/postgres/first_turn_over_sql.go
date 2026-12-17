package postgres

// firstTurnOverSQL is the single SQL expression of "the session's first turn is
// over" (#1007): the session wrote a non-system message, or it recorded a token
// request. It expects the session aliased as `s`. Shared by the chain-alive
// queries (FindAliveChainLaunch, ListOpenCreditSessions); keep it in sync with
// domain.FirstTurnOver.
const firstTurnOverSQL = `(EXISTS (
			SELECT 1 FROM messages msg
			WHERE msg.author_session = s.id
			  AND msg.deleted_at IS NULL
			  AND msg.kind <> 'system'
		)
		OR EXISTS (
			SELECT 1 FROM session_metrics sm
			WHERE sm.session_id = s.id
			  AND COALESCE(sm.tokens_request_count, 0) > 0
		))`
