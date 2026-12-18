package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// rawWakeup is a wakeup as read from the database, with who set it.
type rawWakeup struct {
	number, tid, setByAgentID, setByOwnerID int64
	body, state, days, setBy, setByName     string
	setByType, setByOwnerName, setBySess    string
	firstAt, endsAt, setAt                  time.Time
	intervalSec, lastDeliveredCount         *int
	nextAt, lastAt, finishedAt              *time.Time
	fireCount                               int
	endReason                               *string
}

// hidesSetter tells whether the one who set the wakeup is a foreign agent
// whose name the viewer must not see.
func (rw rawWakeup) hidesSetter(viewerUserID int64) bool {
	return isForeignOwner(viewerUserID, rw.setByOwnerID) && !isHumanAgentType(rw.setByType) && !domain.IsGuestAgentType(rw.setByType)
}

// loadThreadWakeups loads the wakeups of a thread, split into the active ones
// and the ended ones.
func (rt *Router) loadThreadWakeups(ctx context.Context, actor domain.Actor, threadID int64, agentsMap map[int64]agentIdentityRow) (active, ended []threadWakeupResponse) {
	active = make([]threadWakeupResponse, 0)
	ended = make([]threadWakeupResponse, 0)
	if rt.deps.DB == nil {
		return active, ended
	}
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT w.number, w.thread_id, w.body, w.state, w.first_fire_at,
			       w.interval_seconds, COALESCE(w.days, ''), w.ends_at, w.next_fire_at, w.fire_count,
			       w.last_fired_at, w.last_delivered_count, w.set_at, w.end_reason, w.finished_at,
			       COALESCE(a.id, 0),
			       CASE
			         WHEN a.id IS NULL THEN ''
			         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
			         ELSE a.name || '@' || m.name
			       END,
			       COALESCE(a.name, ''),
			       COALESCE(a.agent_type, ''),
			       COALESCE(a.user_id, m.owner_user_id, 0),
			       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
			       COALESCE(s.code, '')
			FROM wakeups w
			LEFT JOIN agents a ON a.id = w.set_by_agent
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users ou ON ou.id = COALESCE(a.user_id, m.owner_user_id)
			LEFT JOIN sessions s ON s.id = w.set_by_session
			WHERE w.thread_id = $1
			ORDER BY w.number ASC
		`, threadID)
	if err != nil {
		return active, ended
	}
	defer rows.Close()
	nowWake := rt.deps.Clock.Now().UTC()
	var rawWakes []rawWakeup
	var foreignWakeAgentIDs []int64
	for rows.Next() {
		var rw rawWakeup
		if err := rows.Scan(
			&rw.number, &rw.tid, &rw.body, &rw.state, &rw.firstAt,
			&rw.intervalSec, &rw.days, &rw.endsAt, &rw.nextAt, &rw.fireCount,
			&rw.lastAt, &rw.lastDeliveredCount, &rw.setAt, &rw.endReason, &rw.finishedAt,
			&rw.setByAgentID, &rw.setBy, &rw.setByName, &rw.setByType, &rw.setByOwnerID, &rw.setByOwnerName, &rw.setBySess,
		); err != nil {
			continue
		}
		if rw.setByAgentID > 0 && rw.hidesSetter(actor.UserID) {
			if _, ok := agentsMap[rw.setByAgentID]; !ok {
				foreignWakeAgentIDs = append(foreignWakeAgentIDs, rw.setByAgentID)
			}
		}
		rawWakes = append(rawWakes, rw)
	}
	wakePubNames := rt.resolvePublicAgentNames(ctx, foreignWakeAgentIDs, nil)
	for _, rw := range rawWakes {
		w := rw.toJSON(actor.UserID, nowWake, agentsMap, wakePubNames, rt.deps.Location)
		if rw.state == "active" {
			active = append(active, w)
		} else {
			ended = append(ended, w)
		}
	}
	return active, ended
}

// toJSON renders a wakeup for the viewer: the name of a foreign agent that set
// it is replaced by its public one, and its session is hidden.
func (rw rawWakeup) toJSON(viewerUserID int64, now time.Time, agentsMap map[int64]agentIdentityRow, pubNames map[int64]domain.PublicAgentName, loc *time.Location) threadWakeupResponse {
	setBy := rw.setBy
	setBySess := rw.setBySess
	if rw.hidesSetter(viewerUserID) {
		if ident, ok := agentsMap[rw.setByAgentID]; ok {
			setBy = ident.publicNameForForeign()
		} else if pn, ok := pubNames[rw.setByAgentID]; ok {
			setBy = pn.Name
		} else {
			setBy = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
				OwnerDisplayName: rw.setByOwnerName,
				AgentType:        rw.setByType,
			}).Name
		}
		setBySess = ""
	}
	pres := buildWakeupPresentation(now, rw.firstAt, rw.endsAt, rw.intervalSec, rw.days, rw.nextAt, rw.finishedAt, loc)
	var lastDeliveredAt *string
	if rw.lastAt != nil && rw.lastDeliveredCount != nil && *rw.lastDeliveredCount > 0 {
		lastDeliveredAt = ptrOf(rw.lastAt.UTC().Format(time.RFC3339Nano))
	}
	return threadWakeupResponse{
		Body:               rw.body,
		Cadence:            pres.Cadence,
		Days:               nullableStrPtr(rw.days),
		EndLabel:           pres.EndLabel,
		EndReason:          rw.endReason,
		EndsAt:             rw.endsAt.UTC().Format(time.RFC3339Nano),
		FinishedAt:         nullableTimeStr(rw.finishedAt),
		FinishedLabel:      pres.FinishedLabel,
		FireCount:          rw.fireCount,
		FirstAtTime:        rw.firstAt.UTC().Format(time.RFC3339Nano),
		IntervalSeconds:    rw.intervalSec,
		LastAtTime:         nullableTimeStr(rw.lastAt),
		LastDeliveredAt:    lastDeliveredAt,
		LastDeliveredCount: rw.lastDeliveredCount,
		MaxFires:           pres.MaxTimes,
		MaxTimes:           pres.MaxTimes,
		NextAt:             nullableTimeStr(rw.nextAt),
		NextLabel:          pres.NextLabel,
		Number:             rw.number,
		SetBy:              nullableStrPtr(setBy),
		SetBySession:       nullableStrPtr(setBySess),
		SetOn:              rw.setAt.UTC().Format(time.RFC3339Nano),
		State:              rw.state,
		ThreadID:           rw.tid,
		Times:              rw.fireCount,
	}
}
