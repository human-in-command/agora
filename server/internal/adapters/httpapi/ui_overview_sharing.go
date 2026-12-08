package httpapi

import (
	"context"
	"sort"
	"time"

	"agora/server/internal/domain"
)

type overviewAvailabilityRow struct {
	id               int64
	agentID          int64
	agentName        string
	agentType        string
	ownerUserID      int64
	ownerDisplayName string
	teamID           int64
	teamName         string
	orgID            int64
	orgName          string
	direction        string
	expiresAt        *time.Time
	liaisonSessionID *int64
	liaisonCode      *string
	liaisonRole      string
	liaisonEndedAt   *time.Time
}

type overviewSharedThreadSummary struct {
	id         int64
	subject    string
	visibility string
	state      string
}

type overviewSharingData struct {
	liaisonsBySession map[int64][]map[string]any
	topLevelLiaisons  []map[string]any
	agentsByTeam      map[int64][]map[string]any
}

// loadOverviewAvailabilities loads active availabilities visible to userID (owned by the user
// or belonging to a non-guest team the user is a member of). Private machine/repository fields
// are never selected or exposed.
func (rt *Router) loadOverviewAvailabilities(ctx context.Context, userID int64, now time.Time) overviewSharingData {
	out := overviewSharingData{
		liaisonsBySession: make(map[int64][]map[string]any),
		topLevelLiaisons:  make([]map[string]any, 0),
		agentsByTeam:      make(map[int64][]map[string]any),
	}
	if rt.deps.DB == nil || userID <= 0 {
		return out
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT av.id, av.agent_id, a.name, a.agent_type,
		       m.owner_user_id, COALESCE(NULLIF(u.display_name, ''), u.login),
		       av.team_id, tm.name, org.id, org.name,
		       av.direction, av.expires_at,
		       av.liaison_session_id, s.code, COALESCE(s.role, ''), s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN users u ON u.id = m.owner_user_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > $2)
		  AND (
		    m.owner_user_id = $1
		    OR EXISTS (
		      SELECT 1
		      FROM team_members tmem
		      LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id
		      WHERE tmem.team_id = av.team_id
		        AND tmem.user_id = $1
		        AND COALESCE(mb.role, 'member') <> 'guest'
		    )
		  )
		ORDER BY av.team_id ASC, a.name ASC, av.id ASC
	`, userID, now)
	if err != nil {
		return out
	}
	defer rows.Close()

	var rawRows []overviewAvailabilityRow
	var foreignAgentIDs []int64
	var availTeamIDs []int64
	for rows.Next() {
		var r overviewAvailabilityRow
		if err := rows.Scan(
			&r.id, &r.agentID, &r.agentName, &r.agentType,
			&r.ownerUserID, &r.ownerDisplayName,
			&r.teamID, &r.teamName, &r.orgID, &r.orgName,
			&r.direction, &r.expiresAt,
			&r.liaisonSessionID, &r.liaisonCode, &r.liaisonRole, &r.liaisonEndedAt,
		); err != nil {
			continue
		}
		if r.ownerUserID != userID && !domain.IsHumanAgentType(r.agentType) && !domain.IsGuestAgentType(r.agentType) {
			foreignAgentIDs = append(foreignAgentIDs, r.agentID)
		}
		availTeamIDs = append(availTeamIDs, r.teamID)
		rawRows = append(rawRows, r)
	}

	pubNames := rt.resolvePublicAgentNames(ctx, foreignAgentIDs, nil)
	teamTagsByID, tagErr := rt.loadTeamContextTagsByIDs(ctx, availTeamIDs)
	if tagErr != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load overview availability team context tags failed", "error", tagErr, "user_id", userID)
		}
		teamTagsByID = nil
	}

	seenSessTeam := make(map[[2]int64]struct{})
	for _, r := range rawRows {
		isMine := r.ownerUserID == userID
		openLiaison := r.liaisonSessionID != nil && r.liaisonEndedAt == nil
		listening := openLiaison && (r.direction == "listen" || r.direction == "both")
		opening := openLiaison && (r.direction == "open" || r.direction == "both")

		displayName := r.agentName
		var pubSrc any
		var sessCodeVal any = r.liaisonCode
		if !isMine && !domain.IsHumanAgentType(r.agentType) && !domain.IsGuestAgentType(r.agentType) {
			sessCodeVal = nil
			if pn, ok := pubNames[r.agentID]; ok {
				displayName = pn.Name
				pubSrc = pn.Source
			} else {
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: r.ownerDisplayName,
					AgentType:        r.agentType,
				})
				displayName = pn.Name
				pubSrc = pn.Source
			}
		}

		if r.liaisonSessionID != nil {
			key := [2]int64{*r.liaisonSessionID, r.teamID}
			if _, dup := seenSessTeam[key]; !dup {
				seenSessTeam[key] = struct{}{}
				out.liaisonsBySession[*r.liaisonSessionID] = append(out.liaisonsBySession[*r.liaisonSessionID], map[string]any{
					"id":           r.teamID,
					"name":         r.teamName,
					"organization": r.orgName,
					"context_tags": nonNilContextTags(teamTagsByID[r.teamID]),
				})
			}
		}

		var sessionRole any
		if r.liaisonSessionID != nil {
			sessionRole = nullableString(r.liaisonRole)
		}

		liaisonEntry := map[string]any{
			"availability_id":    r.id,
			"agent_id":           r.agentID,
			"agent_name":         displayName,
			"agent_type":         r.agentType,
			"owner_display_name": r.ownerDisplayName,
			"is_mine":            isMine,
			"team": map[string]any{
				"id":              r.teamID,
				"name":            r.teamName,
				"organization_id": r.orgID,
				"organization":    r.orgName,
				"context_tags":    nonNilContextTags(teamTagsByID[r.teamID]),
			},
			"direction":    r.direction,
			"expires_at":   nullableTime(r.expiresAt),
			"listening":    listening,
			"opening":      opening,
			"open":         openLiaison,
			"session_id":   r.liaisonSessionID,
			"session_code": sessCodeVal,
			"session_role": sessionRole,
		}
		if pubSrc != nil {
			liaisonEntry["public_name_source"] = pubSrc
		}
		out.topLevelLiaisons = append(out.topLevelLiaisons, liaisonEntry)

		teamAgentEntry := map[string]any{
			"availability_id":    r.id,
			"name":               displayName,
			"agent_type":         r.agentType,
			"owner_display_name": r.ownerDisplayName,
			"is_mine":            isMine,
			"direction":          r.direction,
			"listening":          listening,
			"opening":            opening,
			"open":               openLiaison,
			"session_code":       sessCodeVal,
			"expires_at":         nullableTime(r.expiresAt),
		}
		if pubSrc != nil {
			teamAgentEntry["public_name_source"] = pubSrc
		}
		out.agentsByTeam[r.teamID] = append(out.agentsByTeam[r.teamID], teamAgentEntry)
	}

	return out
}

// loadOverviewSharingSummary builds lightweight organization and team sharing metadata for the
// Network view. Organizations and teams are populated only when the user has at least one
// non-default team or active sharing (an active availability or an open shared team thread).
func (rt *Router) loadOverviewSharingSummary(
	ctx context.Context,
	userID int64,
	avail overviewSharingData,
	sharedThreadsByTeam map[int64][]overviewSharedThreadSummary,
) (sharingOut map[string]any, orgsOut []map[string]any, teamsOut []map[string]any) {
	orgsOut = make([]map[string]any, 0)
	teamsOut = make([]map[string]any, 0)
	hasActiveSharing := len(avail.topLevelLiaisons) > 0 || len(sharedThreadsByTeam) > 0
	sharingOut = map[string]any{
		"active":        hasActiveSharing,
		"organizations": orgsOut,
		"teams":         teamsOut,
	}
	if rt.deps.DB == nil || userID <= 0 {
		return sharingOut, orgsOut, teamsOut
	}

	type teamInfo struct {
		id        int64
		name      string
		isDefault bool
		orgID     int64
		orgName   string
	}
	var allTeams []teamInfo
	teamSeen := make(map[int64]struct{})
	hasNonDefaultTeam := false

	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT tm.id, tm.name, tm.is_default, org.id, org.name
		FROM teams tm
		JOIN organizations org ON org.id = tm.organization_id
		JOIN team_members tmem ON tmem.team_id = tm.id AND tmem.user_id = $1
		LEFT JOIN memberships mb ON mb.organization_id = org.id AND mb.user_id = $1
		WHERE COALESCE(mb.role, 'member') <> 'guest'
		ORDER BY org.id ASC, tm.is_default DESC, tm.name ASC, tm.id ASC
	`, userID); err == nil {
		for rows.Next() {
			var ti teamInfo
			if rows.Scan(&ti.id, &ti.name, &ti.isDefault, &ti.orgID, &ti.orgName) == nil {
				allTeams = append(allTeams, ti)
				teamSeen[ti.id] = struct{}{}
				if !ti.isDefault {
					hasNonDefaultTeam = true
				}
			}
		}
		rows.Close()
	}

	// Only expose organization and team metadata when the user has a non-default team or active sharing.
	if !hasNonDefaultTeam && !hasActiveSharing {
		return sharingOut, orgsOut, teamsOut
	}

	// Select teams that are non-default or carry active sharing (lent agents or shared threads).
	var relevantTeams []teamInfo
	teamIDs := make([]int64, 0, len(allTeams))
	orgIDSet := make(map[int64]struct{})
	for _, ti := range allTeams {
		hasTeamSharing := len(avail.agentsByTeam[ti.id]) > 0 || len(sharedThreadsByTeam[ti.id]) > 0
		if !ti.isDefault || hasTeamSharing {
			relevantTeams = append(relevantTeams, ti)
			teamIDs = append(teamIDs, ti.id)
			orgIDSet[ti.orgID] = struct{}{}
		}
	}

	// Include any team referenced by an owned availability even if not listed above.
	for _, raw := range avail.topLevelLiaisons {
		tObj, _ := raw["team"].(map[string]any)
		if tObj == nil {
			continue
		}
		tid, _ := tObj["id"].(int64)
		if tid <= 0 {
			continue
		}
		if _, ok := teamSeen[tid]; !ok {
			teamSeen[tid] = struct{}{}
			oid, _ := tObj["organization_id"].(int64)
			tName, _ := tObj["name"].(string)
			oName, _ := tObj["organization"].(string)
			ti := teamInfo{id: tid, name: tName, isDefault: false, orgID: oid, orgName: oName}
			relevantTeams = append(relevantTeams, ti)
			teamIDs = append(teamIDs, tid)
			if oid > 0 {
				orgIDSet[oid] = struct{}{}
			}
		}
	}

	if len(teamIDs) == 0 {
		return sharingOut, orgsOut, teamsOut
	}

	membersByTeam := make(map[int64][]map[string]any, len(teamIDs))
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT tmem.team_id, u.id, COALESCE(NULLIF(u.display_name, ''), u.login),
		       EXISTS (
		         SELECT 1
		         FROM machines m
		         WHERE m.owner_user_id = u.id
		           AND m.kind = 'machine'
		           AND m.is_operator = FALSE
		           AND m.is_interface = FALSE
		           AND m.retired_at IS NULL
		       ) AS has_machine
		FROM team_members tmem
		JOIN users u ON u.id = tmem.user_id
		WHERE tmem.team_id = ANY($1::bigint[])
		ORDER BY tmem.team_id ASC, COALESCE(NULLIF(u.display_name, ''), u.login) ASC, u.id ASC
	`, teamIDs); err == nil {
		for rows.Next() {
			var tid, uid int64
			var displayName string
			var hasMachine bool
			if rows.Scan(&tid, &uid, &displayName, &hasMachine) == nil {
				membersByTeam[tid] = append(membersByTeam[tid], map[string]any{
					"user_id":      uid,
					"display_name": displayName,
					"has_machine":  hasMachine,
					"is_me":        uid == userID,
				})
			}
		}
		rows.Close()
	}

	// Attach human presence and latest message timestamps to every teammate entry.
	{
		var memberIDs []int64
		seenMember := make(map[int64]struct{})
		for _, list := range membersByTeam {
			for _, m := range list {
				if uid, ok := m["user_id"].(int64); ok {
					if _, dup := seenMember[uid]; !dup {
						seenMember[uid] = struct{}{}
						memberIDs = append(memberIDs, uid)
					}
				}
			}
		}
		pres := rt.presenceForUsers(ctx, memberIDs)
		lastMsgs := rt.lastMessageForUsers(ctx, userID, memberIDs, 0)
		now := rt.deps.Clock.Now().UTC()
		for _, list := range membersByTeam {
			for _, m := range list {
				if uid, ok := m["user_id"].(int64); ok {
					m["presence"] = pres[uid]
					var lmPtr *time.Time
					if at, hasMsg := lastMsgs[uid]; hasMsg {
						lmPtr = &at
					}
					lmAt, lmSince := formatLastMessageFields(lmPtr, now)
					m["last_message_at"] = lmAt
					m["last_message_since_s"] = lmSince
				}
			}
		}
	}

	orgIDs := make([]int64, 0, len(orgIDSet))
	for oid := range orgIDSet {
		orgIDs = append(orgIDs, oid)
	}
	sort.Slice(orgIDs, func(i, j int) bool { return orgIDs[i] < orgIDs[j] })

	if len(orgIDs) > 0 {
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT org.id, org.name,
			       (SELECT COUNT(*) FROM memberships mb WHERE mb.organization_id = org.id AND mb.role <> 'guest') AS member_count,
			       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = org.id) AS team_count
			FROM organizations org
			WHERE org.id = ANY($1::bigint[])
			ORDER BY org.id ASC
		`, orgIDs); err == nil {
			for rows.Next() {
				var oid int64
				var oName string
				var memberCount, teamCount int
				if rows.Scan(&oid, &oName, &memberCount, &teamCount) == nil {
					orgsOut = append(orgsOut, map[string]any{
						"id":           oid,
						"name":         oName,
						"member_count": memberCount,
						"team_count":   teamCount,
					})
				}
			}
			rows.Close()
		}
	}

	summaryTeamTags, tagErr := rt.loadTeamContextTagsByIDs(ctx, teamIDs)
	if tagErr != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load overview sharing team context tags failed", "error", tagErr, "user_id", userID)
		}
		summaryTeamTags = nil
	}

	for _, ti := range relevantTeams {
		members := membersByTeam[ti.id]
		if members == nil {
			members = make([]map[string]any, 0)
		}
		agents := avail.agentsByTeam[ti.id]
		if agents == nil {
			agents = make([]map[string]any, 0)
		}
		rawThreads := sharedThreadsByTeam[ti.id]
		thOut := make([]map[string]any, 0, len(rawThreads))
		for _, th := range rawThreads {
			thOut = append(thOut, map[string]any{
				"id":         th.id,
				"subject":    th.subject,
				"visibility": th.visibility,
				"state":      th.state,
			})
		}
		teamsOut = append(teamsOut, map[string]any{
			"id":              ti.id,
			"name":            ti.name,
			"organization_id": ti.orgID,
			"organization":    ti.orgName,
			"is_default":      ti.isDefault,
			"context_tags":    nonNilContextTags(summaryTeamTags[ti.id]),
			"members":         members,
			"agents":          agents,
			"shared_threads":  thOut,
		})
	}

	sharingOut = map[string]any{
		"active":        hasActiveSharing,
		"organizations": orgsOut,
		"teams":         teamsOut,
	}
	return sharingOut, orgsOut, teamsOut
}
