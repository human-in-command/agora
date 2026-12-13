package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

func (rt *Router) loadForYouJoinRequests(ctx context.Context, userID int64, now time.Time) []map[string]any {
	joinRequestsOut := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return joinRequestsOut
	}
	if jrRows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (er.thread_id, COALESCE(er.session_id, 0), er.agent_id)
		       er.id, er.thread_id, t.subject, t.team_id,
		       a.id, a.name, a.agent_type, m.name, m.owner_user_id,
		       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
		       s.code, s.role, `+sessionRepoSQLExpr("NULL")+`, COALESCE(er.reason, ''), er.created_at
		FROM entry_requests er
		JOIN threads t ON t.id = er.thread_id
		JOIN agents a ON a.id = er.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users ou ON ou.id = m.owner_user_id
		LEFT JOIN sessions s ON s.id = er.session_id
		WHERE (
		    t.owner_user_id = $1
		    OR EXISTS (
		      SELECT 1 FROM thread_participants hp
		      JOIN agents ha ON ha.id = hp.agent_id
		      WHERE hp.thread_id = t.id AND ha.user_id = $1
		    )
		    OR (t.scope = 'team' AND t.team_id IS NOT NULL AND EXISTS (
		      SELECT 1 FROM team_members tm WHERE tm.team_id = t.team_id AND tm.user_id = $1
		    ))
		  )
		  AND t.state NOT IN ('archived', 'archive')
		  AND er.created_at >= $2
		  AND er.resolved_at IS NULL
		  AND (er.session_id IS NULL OR s.ended_at IS NULL)
		  AND NOT EXISTS (
		    SELECT 1 FROM thread_participants tp
		    WHERE tp.thread_id = er.thread_id
		      AND ((er.session_id IS NOT NULL AND tp.session_id = er.session_id)
		           OR (er.session_id IS NULL AND tp.agent_id = er.agent_id))
		  )
		ORDER BY er.thread_id, COALESCE(er.session_id, 0), er.agent_id, er.created_at DESC
		LIMIT 50
	`, userID, now.Add(-48*time.Hour)); err == nil {
		defer jrRows.Close()
		type rawJR struct {
			id, tid, agentID                     int64
			teamID                               *int64
			tSubj, aName, aType, mName, ownerNm  string
			ownerUID                             *int64
			sCode, sRole, repo                   *string
			reason                               string
			createdAt                            time.Time
		}
		var rawList []rawJR
		var foreignIDs []int64
		for jrRows.Next() {
			var r rawJR
			if err := jrRows.Scan(&r.id, &r.tid, &r.tSubj, &r.teamID, &r.agentID, &r.aName, &r.aType, &r.mName, &r.ownerUID, &r.ownerNm, &r.sCode, &r.sRole, &r.repo, &r.reason, &r.createdAt); err == nil {
				own := r.ownerUID == nil || *r.ownerUID == userID
				if !own && !domain.IsHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
					foreignIDs = append(foreignIDs, r.agentID)
				}
				rawList = append(rawList, r)
			}
		}
		pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
		availByTeam := make(map[int64]map[int64]string)
		for _, r := range rawList {
			own := r.ownerUID == nil || *r.ownerUID == userID
			who := r.aName
			agentOut := r.aName
			sCodeOut := r.sCode
			var ref string
			var pubSrc any
			var ownerDisp any
			if own {
				who = r.aName + "@" + r.mName
				ref = who
				if r.sCode != nil && *r.sCode != "" {
					ref = who + "#" + *r.sCode
				}
			} else if !domain.IsHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
				sCodeOut = nil
				if pn, ok := pubNames[r.agentID]; ok {
					who = pn.Name
					agentOut = pn.Name
					pubSrc = pn.Source
					if pn.Owner != "" {
						ownerDisp = pn.Owner
					}
				} else {
					pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
						OwnerDisplayName: r.ownerNm,
						AgentType:        r.aType,
					})
					who = pn.Name
					agentOut = pn.Name
					pubSrc = pn.Source
					if pn.Owner != "" {
						ownerDisp = pn.Owner
					}
				}
				ref = domain.FormatPublicAgentRef(r.agentID)
				if r.teamID != nil && *r.teamID > 0 {
					refs, loaded := availByTeam[*r.teamID]
					if !loaded {
						refs = rt.lookupAgentAvailabilityRefs(ctx, *r.teamID, foreignIDs)
						availByTeam[*r.teamID] = refs
					}
					if avRef := refs[r.agentID]; avRef != "" {
						ref = avRef
					}
				}
			} else {
				ref = who
			}
			var repoOut any
			if own && r.repo != nil && *r.repo != "" {
				repoOut = *r.repo
			}
			entry := map[string]any{
				"id":             r.id,
				"thread_id":      r.tid,
				"thread_subject": r.tSubj,
				"who":            who,
				"agent":          agentOut,
				"agent_type":     formatAgentTypeV3(r.aType),
				"session_code":   sCodeOut,
				"session_role":   r.sRole,
				"repository":     repoOut,
				"ref":            ref,
				"reason":         r.reason,
				"requested_on":   r.createdAt.UTC().Format(time.RFC3339Nano),
			}
			if !own {
				entry["external"] = true
			}
			if pubSrc != nil {
				entry["public_name_source"] = pubSrc
			}
			if ownerDisp != nil {
				entry["owner_display_name"] = ownerDisp
			}
			joinRequestsOut = append(joinRequestsOut, entry)
		}
	}
	return joinRequestsOut
}
