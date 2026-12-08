package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/ports"
)

// sessionAncestorTeamsSQL returns the teams of the open team threads where the given
// sessions, or any session they descend from, participate. Lineage goes through spawn and
// launch actions (found by target_session_id or by the session id kept in the action result)
// and through sessions.relaunch_of.
//
// The recursion deduplicates on session_id alone, so a cycle or a long relaunch chain stops
// as soon as no new session appears. The two ways of finding an action are separate
// branches so each one uses its own index (000028).
const sessionAncestorTeamsSQL = `
	WITH RECURSIVE ancestor_sessions(session_id) AS (
		SELECT UNNEST($1::bigint[])
		UNION
		SELECT p.parent_id
		FROM ancestor_sessions a
		CROSS JOIN LATERAL (
			SELECT act.requester_session_id AS parent_id
			FROM actions act
			WHERE act.target_session_id = a.session_id
			  AND act.requester_session_id IS NOT NULL
			  AND act.type IN ('agora/host.session.spawn', 'launch', 'spawn')
			  AND act.state IN ('requested', 'in_progress', 'done')
			UNION
			SELECT act.requester_session_id AS parent_id
			FROM actions act
			WHERE (CASE WHEN (act.result->>'session_id') ~ '^[0-9]{1,18}$' THEN (act.result->>'session_id')::bigint END) = a.session_id
			  AND act.requester_session_id IS NOT NULL
			  AND act.type IN ('agora/host.session.spawn', 'launch', 'spawn')
			  AND act.state IN ('requested', 'in_progress', 'done')
			UNION
			SELECT s.relaunch_of AS parent_id
			FROM sessions s
			WHERE s.id = a.session_id AND s.relaunch_of IS NOT NULL
		) p
		WHERE p.parent_id IS NOT NULL
	)
	SELECT DISTINCT t.team_id
	FROM thread_participants tp
	JOIN threads t ON t.id = tp.thread_id
	WHERE t.state = 'open'
	  AND t.team_id IS NOT NULL
	  AND (
	    tp.session_id IN (SELECT session_id FROM ancestor_sessions)
	    OR (
	      tp.session_id IS NULL
	      AND tp.agent_id IN (SELECT agent_id FROM sessions WHERE id IN (SELECT session_id FROM ancestor_sessions))
	    )
	  )
`

type sessionRowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// teamIDsOfSessionAncestors lists the teams to notify for sessionIDs.
func teamIDsOfSessionAncestors(ctx context.Context, q sessionRowsQuerier, sessionIDs []int64) ([]int64, error) {
	rows, err := q.Query(ctx, sessionAncestorTeamsSQL, sessionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var teams []int64
	for rows.Next() {
		var teamID int64
		if err := rows.Scan(&teamID); err != nil {
			return nil, err
		}
		if teamID > 0 {
			teams = append(teams, teamID)
		}
	}
	return teams, rows.Err()
}

// publishSessionTeamUIEvent notifies team channels of any open team threads where the given
// sessions participate so collaborators see live working/presence updates without leaking
// machine internals or private threads.
func (rt *Router) publishSessionTeamUIEvent(ctx context.Context, sessionIDs []int64, eventType string) {
	if rt.deps.EventBus == nil || rt.deps.DB == nil || len(sessionIDs) == 0 {
		return
	}
	teams, err := teamIDsOfSessionAncestors(ctx, rt.deps.DB, sessionIDs)
	if err != nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{})
	now := rt.deps.Clock.Now().UTC()
	for _, teamID := range teams {
		ch := UITeamEventChannel(teamID)
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       eventType,
			Payload:    payload,
			OccurredAt: now,
		})
	}
}

const (
	teamEventAsyncTimeout = 10 * time.Second
	teamEventAsyncSlots   = 4
)

// teamEventSlots bounds the notifications running behind responses.
var teamEventSlots = make(chan struct{}, teamEventAsyncSlots)

// publishSessionTeamUIEventAsync is publishSessionTeamUIEvent off the response path, for
// the connector routes that fire it on every report: the notification is best effort and
// the connector does not wait for it. When every slot is busy it runs inline instead, so an
// event is delayed rather than dropped.
func (rt *Router) publishSessionTeamUIEventAsync(ctx context.Context, sessionIDs []int64, eventType string) {
	if rt.deps.EventBus == nil || rt.deps.DB == nil || len(sessionIDs) == 0 {
		return
	}
	ids := append([]int64(nil), sessionIDs...)
	select {
	case teamEventSlots <- struct{}{}:
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), teamEventAsyncTimeout)
		go func() {
			defer func() { <-teamEventSlots }()
			defer cancel()
			// The middleware recover does not cover this goroutine: a panic here would end
			// the process, for a best-effort notification.
			defer func() {
				if r := recover(); r != nil && rt.deps.Logger != nil {
					rt.deps.Logger.Error("panic publishing session team event",
						"event_type", eventType, "sessions", len(ids), "panic", fmt.Sprint(r))
				}
			}()
			rt.publishSessionTeamUIEvent(bg, ids, eventType)
		}()
	default:
		rt.publishSessionTeamUIEvent(ctx, ids, eventType)
	}
}
