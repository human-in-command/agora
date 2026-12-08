package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// loadSessionContextTags derives, for each session, the work/personal context tags of its
// project, read at request time (nothing is stored). The project is resolved like a thread
// participant's (`loadProjectIndex`: link, remote through host and key aliases, presences,
// agent repository name); a merged project counts as its target. A session without a
// project of the user's, or in an untagged project, gets no tag, so the context filter
// never hides it. Same derivation as loadThreadContexts, one project per session.
func (rt *Router) loadSessionContextTags(ctx context.Context, userID int64, sessionIDs []int64) map[int64][]string {
	out := make(map[int64][]string, len(sessionIDs))
	if rt.deps.DB == nil || userID <= 0 || len(sessionIDs) == 0 {
		return out
	}
	idx := rt.loadProjectIndex(ctx, userID)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, `+sessionProjectColumnsSQL+`
		FROM sessions s
		`+sessionProjectJoinsSQL+`
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sid int64
		var sp sessionProjectRow
		if rows.Scan(append([]any{&sid}, sp.dest()...)...) != nil {
			continue
		}
		if p, ok := sp.resolve(userID, idx); ok {
			out[sid] = domain.ThreadContextTags([][]string{p.ContextTags})
		}
	}
	return out
}

// sessionContextTagsJSON is the `context_tags` value of a session: never null.
func sessionContextTagsJSON(byID map[int64][]string, sessionID int64) []string {
	if tags := byID[sessionID]; tags != nil {
		return tags
	}
	return []string{}
}
