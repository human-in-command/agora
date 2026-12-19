package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"agora/server/internal/domain"
)

// lastVisibleMessage is the latest message of a thread a reader would see.
type lastVisibleMessage struct {
	id     int64
	kind   string
	author *string
}

// loadNextWakeups reads the next active wakeup of each thread.
func (rt *Router) loadNextWakeups(ctx context.Context, ids []int64, into map[int64]forYouNextWakeup) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
		       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
		FROM wakeups
		WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
		ORDER BY thread_id, next_fire_at ASC, id ASC
	`, ids)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		var at time.Time
		var w forYouNextWakeup
		if rows.Scan(&tid, &at, &w.Body, &w.Recurring) == nil {
			w.At = at.UTC().Format(time.RFC3339Nano)
			into[tid] = w
		}
	}
}

// lastVisibleRow is a last-visible-message row with the author's identity.
type lastVisibleRow struct {
	tid      int64
	msg      lastVisibleMessage
	agentID  int64
	agentTyp string
	ownerUID int64
}

// isForeignNamed tells that the author is a non-human, non-guest agent of
// another owner: the viewer sees a public name instead.
func (r lastVisibleRow) isForeignNamed(viewerID int64) bool {
	return r.msg.author != nil && r.agentID > 0 && isForeignOwner(viewerID, r.ownerUID) &&
		!isHumanAgentType(r.agentTyp) && !domain.IsGuestAgentType(r.agentTyp)
}

// loadLastVisibleMessages reads the latest visible message of each thread; the
// author of a foreign agent shows under its public name.
func (rt *Router) loadLastVisibleMessages(ctx context.Context, actor domain.Actor, ids []int64, into map[int64]lastVisibleMessage) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.tid, m.id, m.kind,
		       CASE
		         WHEN a.id IS NULL THEN NULL
		         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
		         ELSE a.name || '@' || mach.name
		       END,
		       COALESCE(a.id, 0),
		       COALESCE(a.name, ''),
		       COALESCE(a.agent_type, ''),
		       COALESCE(a.user_id, mach.owner_user_id, 0)
		FROM unnest($1::bigint[]) AS t(tid)
		JOIN LATERAL (
		    SELECT id, kind, author_agent
		    FROM messages
		    WHERE thread_id = t.tid
		      AND deleted_at IS NULL
		      AND archived_at IS NULL
		      AND NOT (
		          kind = 'system'
		          AND event = 'goal'
		          AND (event_data->>'confirmed' = 'true' OR event_data->>'reconfirme' = 'true')
		      )
		    ORDER BY id DESC
		    LIMIT 1
		) m ON true
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
	`, ids)
	if err != nil {
		return
	}
	defer rows.Close()
	var (
		list       []lastVisibleRow
		foreignIDs []int64
	)
	for rows.Next() {
		var r lastVisibleRow
		var agentName string
		if rows.Scan(&r.tid, &r.msg.id, &r.msg.kind, &r.msg.author, &r.agentID, &agentName, &r.agentTyp, &r.ownerUID) != nil {
			continue
		}
		if r.isForeignNamed(actor.UserID) {
			foreignIDs = append(foreignIDs, r.agentID)
		}
		list = append(list, r)
	}
	pub := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
	for _, r := range list {
		if r.isForeignNamed(actor.UserID) {
			pn, ok := pub[r.agentID]
			if !ok {
				pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.agentTyp})
			}
			masked := pn.Name
			r.msg.author = &masked
		}
		into[r.tid] = r.msg
	}
}

// excerptRow is one of the latest messages of a thread with its author's
// identity.
type excerptRow struct {
	tid, agentID, ownerUID           int64
	author, aName, aType, aRepo, exc string
	sCode, sRole, evt                *string
	evtRaw                           []byte
	createdAt                        time.Time
}

// loadThreadExcerpts reads the three latest non-system messages of each thread.
func (rt *Router) loadThreadExcerpts(ctx context.Context, actor domain.Actor, ids []int64, into map[int64][]forYouExcerpt) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.tid,
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
		       a.id, a.name,
		       COALESCE(a.user_id, mach.owner_user_id, 0),
		       s.code, s.role, a.agent_type, `+sessionRepoSQLExpr("'aucun'")+`,
		       COALESCE(NULLIF(m.summary, ''), LEFT(m.content, 160)),
		       m.created_at, m.event, m.event_data
		FROM unnest($1::bigint[]) AS t(tid)
		JOIN LATERAL (
		    SELECT id, author_agent, author_session, summary, content, created_at, event, event_data
		    FROM messages
		    WHERE thread_id = t.tid AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
		    ORDER BY id DESC
		    LIMIT 3
		) m ON true
		JOIN agents a ON a.id = m.author_agent
		JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN sessions s ON s.id = m.author_session
		ORDER BY t.tid ASC, m.id DESC
	`, ids)
	if err != nil {
		return
	}
	defer rows.Close()
	var (
		list       []excerptRow
		foreignIDs []int64
	)
	for rows.Next() {
		var r excerptRow
		if rows.Scan(&r.tid, &r.author, &r.agentID, &r.aName, &r.ownerUID, &r.sCode, &r.sRole, &r.aType, &r.aRepo, &r.exc, &r.createdAt, &r.evt, &r.evtRaw) != nil {
			continue
		}
		if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
			foreignIDs = append(foreignIDs, r.agentID)
		}
		list = append(list, r)
	}
	pub := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
	for _, r := range list {
		into[r.tid] = append(into[r.tid], excerptOf(r, actor.UserID, pub))
	}
}

// excerptOf shows a message excerpt; a foreign agent keeps only a public name.
func excerptOf(r excerptRow, viewerID int64, pub map[int64]domain.PublicAgentName) forYouExcerpt {
	var evtData any
	if len(r.evtRaw) > 0 {
		_ = json.Unmarshal(r.evtRaw, &evtData)
	}
	isForeign := isForeignOwner(viewerID, r.ownerUID)
	isGuest := isGatewayParticipant(r.aType, "", r.author)
	out := forYouExcerpt{
		Author:            r.author,
		AuthorRepo:        r.aRepo,
		AuthorType:        r.aType,
		AuteurSessionCode: r.sCode,
		AuteurSessionRole: r.sRole,
		CreatedAt:         r.createdAt.UTC().Format(time.RFC3339Nano),
		Event:             r.evt,
		EventData:         evtData,
		Excerpt:           r.exc,
		External:          isForeign || isGuest,
	}
	if isForeign {
		if !isHumanAgentType(r.aType) && !isGuest {
			pn, ok := pub[r.agentID]
			if !ok {
				pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType})
			}
			out.Author = pn.Name
			src := pn.Source
			out.PublicNameSource = &src
			out.AuteurSessionCode = nil
		}
		out.AuthorRepo = ""
	}
	return out
}
