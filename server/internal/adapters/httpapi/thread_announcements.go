package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// announcementResponse is the announcement of a message: who took it, if
// anyone. taken_by is the taker's identity object, or only their session id
// when the agent is unknown; null while the announcement is open.
type announcementResponse struct {
	Mine           bool                 `json:"mine"`
	State          string               `json:"state"`
	TakenAt        *string              `json:"taken_at"`
	TakenBy        any                  `json:"taken_by"`
	TakenByAgent   *int64               `json:"taken_by_agent"`
	TakenBySession *int64               `json:"taken_by_session"`
	Team           announcementTeamJSON `json:"team"`
	TeamID         int64                `json:"team_id"`
}

// announcementTakenBySession is taken_by when the taking agent could not be loaded.
type announcementTakenBySession struct {
	SessionID *int64 `json:"session_id"`
}

func (rt *Router) buildAnnouncementMap(ctx context.Context, actor domain.Actor, msgIDs []int64) map[int64]announcementResponse {
	out := make(map[int64]announcementResponse)
	if rt.deps.DB == nil || len(msgIDs) == 0 {
		return out
	}
	type annRow struct {
		msgID          int64
		teamID         int64
		teamName       string
		takenByAgent   *int64
		takenBySession *int64
		takenAt        *time.Time
	}
	var rawRows []annRow
	agentSet := make(map[int64]struct{})
	sessSet := make(map[int64]struct{})
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT a.message_id, a.team_id, COALESCE(t.name, ''),
		       at.agent_id, at.session_id, at.taken_at
		FROM announcements a
		LEFT JOIN teams t ON t.id = a.team_id
		LEFT JOIN announcement_takes at ON at.message_id = a.message_id AND at.released_at IS NULL
		WHERE a.message_id = ANY($1::bigint[])
	`, msgIDs)
	if err != nil {
		return out
	}
	for rows.Next() {
		var r annRow
		if err := rows.Scan(&r.msgID, &r.teamID, &r.teamName, &r.takenByAgent, &r.takenBySession, &r.takenAt); err == nil {
			rawRows = append(rawRows, r)
			if r.takenByAgent != nil && *r.takenByAgent > 0 {
				agentSet[*r.takenByAgent] = struct{}{}
			}
			if r.takenBySession != nil && *r.takenBySession > 0 {
				sessSet[*r.takenBySession] = struct{}{}
			}
		}
	}
	rows.Close()

	agentIDs := make([]int64, 0, len(agentSet))
	for id := range agentSet {
		agentIDs = append(agentIDs, id)
	}
	sessIDs := make([]int64, 0, len(sessSet))
	for id := range sessSet {
		sessIDs = append(sessIDs, id)
	}
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessIDs)

	for _, r := range rawRows {
		state := "open"
		var takenByObj any
		mine := false
		if r.takenByAgent != nil {
			state = "taken"
			ident, ok := agentsMap[*r.takenByAgent]
			if ok {
				if r.takenBySession != nil {
					ident.SessionID = r.takenBySession
					if sr, sOK := sessMap[*r.takenBySession]; sOK {
						if sr.code != "" {
							c := sr.code
							ident.SessionCode = &c
						}
						if sr.role != "" {
							rl := sr.role
							ident.SessionRole = &rl
						}
					}
				}
				takenByObj = ident.toJSONForViewer(actor.UserID)
			} else {
				takenByObj = announcementTakenBySession{SessionID: r.takenBySession}
			}
			if actor.AgentID > 0 && *r.takenByAgent == actor.AgentID &&
				((actor.SessionID == 0 && r.takenBySession == nil) || (r.takenBySession != nil && *r.takenBySession == actor.SessionID)) {
				mine = true
			} else if actor.UserID > 0 && r.takenBySession == nil && ok && ident.OwnerUserID == actor.UserID && isHumanAgentType(ident.AgentType) {
				mine = true
			}
		}
		out[r.msgID] = announcementResponse{
			Mine:           mine,
			State:          state,
			TakenAt:        nullableTimeStr(r.takenAt),
			TakenBy:        takenByObj,
			TakenByAgent:   r.takenByAgent,
			TakenBySession: r.takenBySession,
			Team:           announcementTeamJSON{ID: r.teamID, Name: r.teamName},
			TeamID:         r.teamID,
		}
	}
	return out
}
