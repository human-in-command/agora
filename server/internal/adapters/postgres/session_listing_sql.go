package postgres

// sessionListedSQL is the one rule that decides whether a session belongs to the
// lists that show sessions — the interface's session list and its Network view
// (one query) and `odea pulse` (the other). It takes the alias under which the
// query exposes the session's latest active handoff state.
//
// A sleeping session — ended, with a hibernated handoff — is listed only while an
// open, unarchived thread could still wake it; nothing else brings it back.
// Nothing is deleted when it has none: a reopened thread lists it again. Any other
// session keeps its own window, a week of history including what has ended.
//
// The same rule exists in Go, for the code that decides gestures rather than
// listings: domain.SleepingSessionHiddenFromLists.
//
// otherwise is the window the query applied to every other session before this
// rule existed, kept as it is: only a sleeping session changes what it must prove.
func sessionListedSQL(handoffState, otherwise string) string {
	return `(
		CASE WHEN ` + handoffState + ` = 'hibernated'
			THEN EXISTS (
				SELECT 1
				FROM thread_participants tp
				JOIN threads t ON t.id = tp.thread_id
				WHERE tp.session_id = s.id
				  AND t.state = 'open'
				  AND t.archived_at IS NULL
			)
			ELSE ` + otherwise + `
		END
	)`
}
