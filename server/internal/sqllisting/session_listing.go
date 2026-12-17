// Package sqllisting holds the one SQL rule that decides whether a session belongs
// to a list that shows sessions. The postgres adapter's queries and the httpapi
// overview query all read it, so the sessions list, the Network view and
// `odea pulse` cannot drift apart, and a reviewer reads the rule once.
package sqllisting

// SessionListed is the rule, given the alias under which the query exposes the
// session's latest active handoff state.
//
// A sleeping session — ended, with a hibernated handoff — is listed only while one
// of its threads is open and unarchived: that is the place a message would reach it.
// With none it is asleep for nobody, so it hides. That is a listing rule, not a claim
// that nothing can wake it — an invitation by its code still does — and nothing is
// deleted: a reopened thread lists it again. Any other session keeps its own window,
// which the caller passes as `otherwise`.
//
// The same rule exists in Go, for the code that decides gestures rather than
// listings: domain.SleepingSessionHiddenFromLists.
//
// `otherwise` is the condition the query applied to every session before this rule
// existed, kept as it is: only a sleeping session changes what it must prove.
func SessionListed(handoffState, otherwise string) string {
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
