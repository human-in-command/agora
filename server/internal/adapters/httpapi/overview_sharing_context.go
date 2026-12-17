package httpapi

// The Work / Personal filter on the Network view (agora#111). Under a filter, the payloads of
// GET /api/v3/ui/overview, /api/v3/ui/recent and /api/v3/pulse lose the other context's
// sessions and threads, and every cross-reference, count and series follows, so the scene,
// its counters, panels and timeline need no client-side filtering. A session or thread with
// no tag (no project, or an untagged one) or both tags always stays.

// filterOverviewSharing: liaisons of hidden sessions leave, so do team agents of hidden
// sessions and shared threads that left; a team whose whole activity left goes too.
func filterOverviewSharing(payload *uiOverviewResponse, sessions []uiOverviewSession, threads []uiOverviewThread, hiddenThreadIDs map[int64]bool, hiddenCodes map[string]bool, teamVisible map[int64]bool) {
	teamHidden := func(id int64) bool {
		v, known := teamVisible[id]
		return known && !v
	}
	payload.Liaisons = filterOverviewLiaisons(payload.Liaisons, hiddenCodes, teamHidden)
	for i := range sessions {
		if len(sessions[i].Liaisons) > 0 {
			kept := make([]uiOverviewSessionLiaison, 0, len(sessions[i].Liaisons))
			for _, l := range sessions[i].Liaisons {
				if !teamHidden(l.ID) {
					kept = append(kept, l)
				}
			}
			if len(kept) != len(sessions[i].Liaisons) {
				sessions[i].Liaisons = kept
			}
		}
	}
	liaisons := payload.Liaisons
	teams := filterOverviewTeams(payload.Teams, hiddenThreadIDs, hiddenCodes, teamVisible)
	payload.Teams = teams
	keptOrgIDs := overviewKeptOrgIDs(teams, liaisons)
	filterOrgs := func(list []uiOverviewOrg) []uiOverviewOrg {
		return filterOverviewOrgs(list, teams, liaisons, keptOrgIDs)
	}
	payload.Organizations = filterOrgs(payload.Organizations)
	sh := payload.Sharing
	sh.Teams = filterOverviewTeams(sh.Teams, hiddenThreadIDs, hiddenCodes, teamVisible)
	sh.Organizations = filterOrgs(sh.Organizations)
	sh.Active = overviewSharingActive(liaisons, teams, threads)
	payload.Sharing = sh
}

// filterOverviewLiaisons drops the liaisons of hidden teams and of hidden sessions.
func filterOverviewLiaisons(list []uiOverviewLiaison, hiddenCodes map[string]bool, teamHidden func(int64) bool) []uiOverviewLiaison {
	keptLiaisons := make([]uiOverviewLiaison, 0, len(list))
	for _, l := range list {
		if teamHidden(l.Team.ID) {
			continue
		}
		if c := derefStrPtr(l.SessionCode); c != "" && hiddenCodes[c] {
			continue
		}
		keptLiaisons = append(keptLiaisons, l)
	}
	return keptLiaisons
}

// filterOverviewTeams drops hidden teams and, within kept teams, the agents of hidden
// sessions and the shared threads that left. The team rule (`teamVisible`, shared with the
// Teams tab) decides when it is known; only without it does a team whose whole activity left go.
func filterOverviewTeams(list []uiOverviewTeam, hiddenThreadIDs map[int64]bool, hiddenCodes map[string]bool, teamVisible map[int64]bool) []uiOverviewTeam {
	teamHidden := func(id int64) bool {
		v, known := teamVisible[id]
		return known && !v
	}
	out := make([]uiOverviewTeam, 0, len(list))
	for _, team := range list {
		if teamHidden(team.ID) {
			continue
		}
		agents := team.Agents
		shared := team.SharedThreads
		keptAgents := filterOverviewTeamAgents(agents, hiddenCodes)
		keptShared := filterOverviewSharedThreads(shared, hiddenThreadIDs)
		hadActivity := len(agents) > 0 || len(shared) > 0
		if teamVisible == nil && hadActivity && len(keptAgents) == 0 && len(keptShared) == 0 {
			continue
		}
		if len(keptAgents) == len(agents) && len(keptShared) == len(shared) {
			out = append(out, team)
			continue
		}
		c := team
		c.Agents = keptAgents
		c.SharedThreads = keptShared
		out = append(out, c)
	}
	return out
}

// filterOverviewTeamAgents keeps the agents whose session code is not hidden.
func filterOverviewTeamAgents(agents []uiOverviewTeamAgent, hiddenCodes map[string]bool) []uiOverviewTeamAgent {
	keptAgents := make([]uiOverviewTeamAgent, 0, len(agents))
	for _, a := range agents {
		if c := derefStrPtr(a.SessionCode); c == "" || !hiddenCodes[c] {
			keptAgents = append(keptAgents, a)
		}
	}
	return keptAgents
}

// filterOverviewSharedThreads keeps the shared threads that did not leave.
func filterOverviewSharedThreads(shared []uiOverviewSharedThread, hiddenThreadIDs map[int64]bool) []uiOverviewSharedThread {
	keptShared := make([]uiOverviewSharedThread, 0, len(shared))
	for _, th := range shared {
		if !hiddenThreadIDs[th.ID] {
			keptShared = append(keptShared, th)
		}
	}
	return keptShared
}

// overviewKeptOrgIDs collects the organization ids still referenced by kept teams and liaisons.
func overviewKeptOrgIDs(teams []uiOverviewTeam, liaisons []uiOverviewLiaison) map[int64]bool {
	keptOrgIDs := make(map[int64]bool)
	for _, t := range teams {
		keptOrgIDs[t.OrganizationID] = true
	}
	for _, l := range liaisons {
		keptOrgIDs[l.Team.OrganizationID] = true
	}
	return keptOrgIDs
}

// filterOverviewOrgs keeps the organizations still referenced; when nothing is referenced,
// the list empties, and with no reference at all the list stays as is.
func filterOverviewOrgs(list []uiOverviewOrg, teams []uiOverviewTeam, liaisons []uiOverviewLiaison, keptOrgIDs map[int64]bool) []uiOverviewOrg {
	if len(teams) == 0 && len(liaisons) == 0 {
		return []uiOverviewOrg{}
	}
	if len(keptOrgIDs) == 0 {
		return list
	}
	out := make([]uiOverviewOrg, 0, len(list))
	for _, o := range list {
		if keptOrgIDs[o.ID] {
			out = append(out, o)
		}
	}
	return out
}

// overviewSharingActive: whether any liaison, team activity or open shared/team thread stays.
func overviewSharingActive(liaisons []uiOverviewLiaison, teams []uiOverviewTeam, threads []uiOverviewThread) bool {
	active := len(liaisons) > 0
	for _, t := range teams {
		if active {
			break
		}
		if len(t.Agents) > 0 {
			active = true
		}
		for _, th := range t.SharedThreads {
			if openThreadState(th.State) {
				active = true
			}
		}
	}
	for _, t := range threads {
		if !active && openThreadState(t.State) && (t.Sharing != nil || t.TeamID != nil) {
			active = true
		}
	}
	return active
}
