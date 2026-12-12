package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// loadSessionSpaces derives, for each session, the SpaceSet of its project,
// read at request time (nothing is stored). The project is resolved like a thread
// participant's (`loadProjectIndex`: link, remote through host and key aliases, presences,
// agent repository name); a merged project counts as its target. A session without a
// project of the user's stays unclassified, so the space filter never hides it.
func (rt *Router) loadSessionSpaces(ctx context.Context, userID int64, sessionIDs []int64) map[int64]domain.SpaceSet {
	out := make(map[int64]domain.SpaceSet, len(sessionIDs))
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
			out[sid] = domain.SpaceSet{
				Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
				AllSpaces: p.AllSpaces,
			}
		}
	}
	return out
}

// setItemSpaces attaches `spaces` and `all_spaces` fields to a JSON object.
func setItemSpaces(item map[string]any, set domain.SpaceSet) {
	item["spaces"] = nonNilStrings(set.Keys)
	item["all_spaces"] = set.AllSpaces
}
