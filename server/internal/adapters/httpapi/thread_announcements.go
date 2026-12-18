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

// announcementRow is an announcement as read from the database, with who
// holds it if anyone.
type announcementRow struct {
	msgID          int64
	teamID         int64
	teamName       string
	takenByAgent   *int64
	takenBySession *int64
	takenAt        *time.Time
}

func (rt *Router) buildAnnouncementMap(ctx context.Context, actor domain.Actor, msgIDs []int64) map[int64]announcementResponse {
	out := make(map[int64]announcementResponse)
	if rt.deps.DB == nil || len(msgIDs) == 0 {
		return out
	}
	var rawRows []announcementRow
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
		var r announcementRow
		if err := rows.Scan(&r.msgID, &r.teamID, &r.teamName, &r.takenByAgent, &r.takenBySession, &r.takenAt); err == nil {
			rawRows = append(rawRows, r)
		}
	}
	rows.Close()

	agentIDs, sessIDs := announcementTakerIDs(rawRows)
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessIDs)
	for _, r := range rawRows {
		out[r.msgID] = announcementToJSON(actor, r, agentsMap, sessMap)
	}
	return out
}

// announcementTakerIDs lists the agents and sessions that hold an announcement.
func announcementTakerIDs(rows []announcementRow) (agentIDs, sessIDs []int64) {
	agentSet := make(map[int64]struct{})
	sessSet := make(map[int64]struct{})
	for _, r := range rows {
		if r.takenByAgent != nil && *r.takenByAgent > 0 {
			agentSet[*r.takenByAgent] = struct{}{}
		}
		if r.takenBySession != nil && *r.takenBySession > 0 {
			sessSet[*r.takenBySession] = struct{}{}
		}
	}
	return int64Keys(agentSet), int64Keys(sessSet)
}

// announcementToJSON renders an announcement for the viewer: open, or taken by
// an agent and whether that taker is the viewer.
func announcementToJSON(actor domain.Actor, r announcementRow, agentsMap map[int64]agentIdentityRow, sessMap map[int64]sessionRuntimeRow) announcementResponse {
	resp := announcementResponse{
		State:          "open",
		TakenAt:        nullableTimeStr(r.takenAt),
		TakenByAgent:   r.takenByAgent,
		TakenBySession: r.takenBySession,
		Team:           announcementTeamJSON{ID: r.teamID, Name: r.teamName},
		TeamID:         r.teamID,
	}
	if r.takenByAgent == nil {
		return resp
	}
	resp.State = "taken"
	ident, known := agentsMap[*r.takenByAgent]
	if known {
		resp.TakenBy = announcementTakerIdentity(actor, r, ident, sessMap)
	} else {
		resp.TakenBy = announcementTakenBySession{SessionID: r.takenBySession}
	}
	resp.Mine = announcementIsMine(actor, r, ident, known)
	return resp
}

// announcementTakerIdentity is the taker's identity object, carrying the
// session it took the announcement with.
func announcementTakerIdentity(actor domain.Actor, r announcementRow, ident agentIdentityRow, sessMap map[int64]sessionRuntimeRow) any {
	if r.takenBySession != nil {
		ident.SessionID = r.takenBySession
		if sr, ok := sessMap[*r.takenBySession]; ok {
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
	return ident.toJSONForViewer(actor.UserID)
}

// announcementIsMine tells whether the viewer holds the announcement: the same
// session of the same agent, or their own human agent without a session.
func announcementIsMine(actor domain.Actor, r announcementRow, ident agentIdentityRow, known bool) bool {
	if actor.AgentID > 0 && *r.takenByAgent == actor.AgentID &&
		((actor.SessionID == 0 && r.takenBySession == nil) || (r.takenBySession != nil && *r.takenBySession == actor.SessionID)) {
		return true
	}
	return actor.UserID > 0 && r.takenBySession == nil && known && ident.OwnerUserID == actor.UserID && isHumanAgentType(ident.AgentType)
}
