package httpapi

import (
	"context"
	"time"

	"odea/server/internal/domain"
)

// forYouJoinRequestJSON is an unresolved entry request shown in For You.
// External, owner_display_name, and public_name_source are absent when unset;
// repository, session_code, and session_role serialize as null when unset.
type forYouJoinRequestJSON struct {
	forYouSpaces
	Agent            string  `json:"agent"`
	AgentType        string  `json:"agent_type"`
	External         bool    `json:"external,omitempty"`
	ID               int64   `json:"id"`
	OwnerDisplayName *string `json:"owner_display_name,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	Reason           string  `json:"reason"`
	Ref              string  `json:"ref"`
	Repository       *string `json:"repository"`
	RequestedOn      string  `json:"requested_on"`
	SessionCode      *string `json:"session_code"`
	SessionRole      *string `json:"session_role"`
	ThreadID         int64   `json:"thread_id"`
	ThreadSubject    string  `json:"thread_subject"`
	Who              string  `json:"who"`
}

func (j *forYouJoinRequestJSON) threadID() int64 { return j.ThreadID }

type forYouJoinRequestRow struct {
	id, tid, agentID                    int64
	teamID                              *int64
	tSubj, aName, aType, mName, ownerNm string
	ownerUID                            *int64
	sCode, sRole, repo                  *string
	reason                              string
	createdAt                           time.Time
}

func (rt *Router) loadForYouJoinRequests(ctx context.Context, userID int64, now time.Time) []forYouJoinRequestJSON {
	joinRequestsOut := make([]forYouJoinRequestJSON, 0)
	jrRows, err := rt.deps.DB.Query(ctx, `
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
	`, userID, now.Add(-48*time.Hour))
	if err != nil {
		return joinRequestsOut
	}
	defer jrRows.Close()
	var rawList []forYouJoinRequestRow
	var foreignIDs []int64
	for jrRows.Next() {
		var r forYouJoinRequestRow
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
		joinRequestsOut = append(joinRequestsOut, rt.buildForYouJoinRequest(ctx, userID, r, pubNames, foreignIDs, availByTeam))
	}
	return joinRequestsOut
}

func (rt *Router) buildForYouJoinRequest(
	ctx context.Context,
	userID int64,
	r forYouJoinRequestRow,
	pubNames map[int64]domain.PublicAgentName,
	foreignIDs []int64,
	availByTeam map[int64]map[int64]string,
) forYouJoinRequestJSON {
	own := r.ownerUID == nil || *r.ownerUID == userID
	who := r.aName
	agentOut := r.aName
	sCodeOut := r.sCode
	var ref string
	var pubSrc *string
	var ownerDisp *string
	if own {
		who = r.aName + "@" + r.mName
		ref = who
		if r.sCode != nil && *r.sCode != "" {
			ref = who + "#" + *r.sCode
		}
	} else if !domain.IsHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
		sCodeOut = nil
		pn, ok := pubNames[r.agentID]
		if !ok {
			pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
				OwnerDisplayName: r.ownerNm,
				AgentType:        r.aType,
			})
		}
		who = pn.Name
		agentOut = pn.Name
		src := pn.Source
		pubSrc = &src
		if pn.Owner != "" {
			owner := pn.Owner
			ownerDisp = &owner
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
	var repoOut *string
	if own && r.repo != nil && *r.repo != "" {
		repo := *r.repo
		repoOut = &repo
	}
	return forYouJoinRequestJSON{
		Agent:            agentOut,
		AgentType:        formatAgentTypeV3(r.aType),
		External:         !own,
		ID:               r.id,
		OwnerDisplayName: ownerDisp,
		PublicNameSource: pubSrc,
		Reason:           r.reason,
		Ref:              ref,
		Repository:       repoOut,
		RequestedOn:      r.createdAt.UTC().Format(time.RFC3339Nano),
		SessionCode:      sCodeOut,
		SessionRole:      r.sRole,
		ThreadID:         r.tid,
		ThreadSubject:    r.tSubj,
		Who:              who,
	}
}
