package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// teamsVisibleUnder reports, for each team id, whether the team stays under the Work /
// Personal filter `mode` (`domain.TeamContextVisible`): it is judged on its threads (closed
// ones included; archived ones left out) and on the availabilities of the user's own agents,
// resolved to their project. The Teams tab (/ui/people) and the Network view (/ui/overview)
// share it, so both screens agree. Without a filter, or on a read error, every team stays.
func (rt *Router) teamsVisibleUnder(ctx context.Context, userID int64, teamIDs []int64, mode string) map[int64]bool {
	out := make(map[int64]bool, len(teamIDs))
	for _, id := range teamIDs {
		out[id] = true
	}
	if mode == "" || mode == domain.SpaceKeyAll || rt.deps.DB == nil || userID <= 0 || len(teamIDs) == 0 {
		return out
	}

	threadsOf := make(map[int64][]int64)
	tids := make([]int64, 0)
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.team_id, t.id
		FROM threads t
		WHERE t.team_id = ANY($1::bigint[]) AND t.state <> 'archived'
	`, teamIDs); err == nil {
		for rows.Next() {
			var team, tid int64
			if rows.Scan(&team, &tid) == nil {
				threadsOf[team] = append(threadsOf[team], tid)
				tids = append(tids, tid)
			}
		}
		rows.Close()
	} else {
		return out
	}
	idx := rt.loadProjectIndex(ctx, userID)
	contexts := rt.loadThreadContextsWith(ctx, userID, tids, idx)

	availOf := make(map[int64][]domain.SpaceSet)
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT av.team_id, a.repo, a.machine_id
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE av.team_id = ANY($1::bigint[]) AND m.owner_user_id = $2
	`, teamIDs, userID); err == nil {
		for rows.Next() {
			var team, machineID int64
			var repo string
			if rows.Scan(&team, &repo, &machineID) != nil {
				continue
			}
			var set domain.SpaceSet
			if p, ok := idx.Resolve(domain.SessionProjectInput{AgentRepo: repo, MachineID: machineID}); ok {
				set = domain.SpaceSet{Keys: domain.UnionSpaceKeys([][]string{p.Spaces}), AllSpaces: p.AllSpaces}
			}
			availOf[team] = append(availOf[team], set)
		}
		rows.Close()
	} else {
		return out
	}

	for _, id := range teamIDs {
		threadSets := make([]domain.SpaceSet, 0, len(threadsOf[id]))
		for _, tid := range threadsOf[id] {
			threadSets = append(threadSets, contexts[tid].spaces)
		}
		out[id] = domain.TeamSpaceVisible(threadSets, availOf[id], mode)
	}
	return out
}

// filterPeopleByContext drops from each organization of a /ui/people payload the cards of
// the teams hidden under the filter. The default team, which holds everyone, always stays;
// members and invitations are access management and are never filtered. No-op without a
// filter.
func filterPeopleByContext(orgs []map[string]any, teamVisible map[int64]bool) {
	if teamVisible == nil {
		return
	}
	for _, o := range orgs {
		teams, ok := o["teams"].([]map[string]any)
		if !ok {
			continue
		}
		kept := keepWhere(teams, func(t map[string]any) bool {
			if def, _ := t["is_default"].(bool); def {
				return true
			}
			v, known := teamVisible[anyInt64(t["id"])]
			return !known || v
		})
		if len(kept) != len(teams) {
			o["teams"] = kept
		}
	}
}

// peopleTeamIDs lists the team ids of a /ui/people payload.
func peopleTeamIDs(orgs []map[string]any) []int64 {
	ids := make([]int64, 0)
	for _, o := range orgs {
		teams, _ := o["teams"].([]map[string]any)
		for _, t := range teams {
			ids = append(ids, anyInt64(t["id"]))
		}
	}
	return ids
}

// overviewTeamIDs lists the team ids an overview payload refers to (teams, sharing teams,
// liaisons).
func overviewTeamIDs(payload map[string]any) []int64 {
	seen := make(map[int64]bool)
	ids := make([]int64, 0)
	add := func(v any) {
		if id := anyInt64(v); id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, t := range mapList(payload["teams"]) {
		add(t["id"])
	}
	if sh, ok := payload["sharing"].(map[string]any); ok {
		for _, t := range mapList(sh["teams"]) {
			add(t["id"])
		}
	}
	for _, l := range mapList(payload["liaisons"]) {
		if team, ok := l["team"].(map[string]any); ok {
			add(team["id"])
		}
	}
	return ids
}

// filterLaunchOffersByContext drops from launch offers the repositories of the other
// context's projects (`repositories` and `repository_details`, which share their items).
// `keepRepo`: a repository the caller already chose (prefilled from a project), kept under any
// filter. A thread's own launch read (/ui/threads/{id}/launch) is never filtered. No-op
// without a filter.
func filterLaunchOffersByContext(offers []map[string]any, mode, keepRepo string) {
	if mode == "" || mode == domain.SpaceKeyAll {
		return
	}
	keep := func(item any) bool {
		m, ok := item.(map[string]any)
		if !ok {
			return true
		}
		if name, _ := m["name"].(string); keepRepo != "" && name == keepRepo {
			return true
		}
		return domain.SpaceSetVisible(spaceSetOf(m), mode)
	}
	for _, o := range offers {
		for _, key := range []string{"repositories", "repository_details"} {
			list, ok := o[key].([]any)
			if !ok {
				continue
			}
			kept := make([]any, 0, len(list))
			for _, it := range list {
				if keep(it) {
					kept = append(kept, it)
				}
			}
			o[key] = kept
		}
	}
}
