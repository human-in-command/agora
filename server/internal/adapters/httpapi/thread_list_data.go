package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// threadListPin is the pin or mark a viewer set on a thread.
type threadListPin struct {
	kind     string
	note     *string
	pinnedAt time.Time
}

// threadListLastMessage is the last visible message of a thread; author is
// already masked for a foreign agent.
type threadListLastMessage struct {
	id     int64
	kind   string
	author *string
}

// threadListRawLastMessage is a last message as read from the database, before
// the author of a foreign agent is replaced by its public name.
type threadListRawLastMessage struct {
	tid     int64
	mid     int64
	kind    string
	agentID *int64
	aType   string
	ownerID int64
	author  *string
}

// isForeignAgent tells whether the author is an agent of another owner, whose
// name the viewer must not see.
func (r threadListRawLastMessage) isForeignAgent(viewerUserID int64) bool {
	return r.agentID != nil && *r.agentID > 0 && isForeignOwner(viewerUserID, r.ownerID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType)
}

// visibleAuthor is the author as the viewer may see it: a foreign agent shows
// its public name.
func (r threadListRawLastMessage) visibleAuthor(viewerUserID int64, agentsMap map[int64]agentIdentityRow, extraPub map[int64]domain.PublicAgentName) *string {
	if !r.isForeignAgent(viewerUserID) {
		return r.author
	}
	var pub string
	if ident, ok := agentsMap[*r.agentID]; ok {
		pub = ident.publicNameForForeign()
	} else if pn, ok := extraPub[*r.agentID]; ok {
		pub = pn.Name
	} else {
		pub = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType}).Name
	}
	return &pub
}

// loadThreadListHumanAgentID resolves the operator's human agent, the one
// behind me_participant.
func (rt *Router) loadThreadListHumanAgentID(ctx context.Context, userID int64) int64 {
	var humanAgentID int64
	if rt.deps.DB == nil || userID <= 0 {
		return humanAgentID
	}
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT id FROM agents
		WHERE user_id = $1 AND agent_type IN ('human', 'humain')
		ORDER BY id ASC LIMIT 1
	`, userID).Scan(&humanAgentID)
	return humanAgentID
}

// loadThreadListPins loads the pins and marks of a user on the listed threads.
func (rt *Router) loadThreadListPins(ctx context.Context, userID int64, threadIDs []int64) map[int64]threadListPin {
	pins := make(map[int64]threadListPin)
	if rt.deps.DB == nil || userID <= 0 {
		return pins
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT thread_id, kind, note, pinned_at
		FROM thread_pins
		WHERE user_id = $1 AND thread_id = ANY($2::bigint[])
	`, userID, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			var pr threadListPin
			if err := rows.Scan(&tid, &pr.kind, &pr.note, &pr.pinnedAt); err == nil {
				pins[tid] = pr
			}
		}
	}
	return pins
}

// loadThreadListMessageCounts loads the total and per-participant message
// counts in a single pass.
func (rt *Router) loadThreadListMessageCounts(ctx context.Context, threadIDs []int64) (map[int64]int, map[[2]int64]int) {
	msgCounts := make(map[int64]int)
	partMsgCounts := make(map[[2]int64]int)
	if rt.deps.DB == nil {
		return msgCounts, partMsgCounts
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT thread_id,
		       CASE WHEN author_agent IS NOT NULL AND kind != 'system' THEN author_agent ELSE 0 END,
		       COUNT(*)
		FROM messages
		WHERE thread_id = ANY($1::bigint[]) AND deleted_at IS NULL AND archived_at IS NULL
		GROUP BY 1, 2
	`, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid, aid int64
			var c int
			if err := rows.Scan(&tid, &aid, &c); err == nil {
				msgCounts[tid] += c
				if aid > 0 {
					partMsgCounts[[2]int64{tid, aid}] = c
				}
			}
		}
	}
	return msgCounts, partMsgCounts
}

// loadThreadListOpenRequests loads the open request count per thread.
func (rt *Router) loadThreadListOpenRequests(ctx context.Context, threadIDs []int64) map[int64]int {
	openReqs := make(map[int64]int)
	if rt.deps.DB == nil {
		return openReqs
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT m.thread_id, COUNT(DISTINCT m.id)
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id
		WHERE m.thread_id = ANY($1::bigint[])
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND m.answered_at IS NULL
		  AND rs.done_at IS NULL
		GROUP BY m.thread_id
	`, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			var c int
			if err := rows.Scan(&tid, &c); err == nil {
				openReqs[tid] = c
			}
		}
	}
	return openReqs
}

// loadThreadListLastMessages loads the last visible message per thread with a
// backward index scan per thread.
func (rt *Router) loadThreadListLastMessages(ctx context.Context, viewerUserID int64, threadIDs []int64, agentsMap map[int64]agentIdentityRow) map[int64]threadListLastMessage {
	lastMsgInfo := make(map[int64]threadListLastMessage)
	if rt.deps.DB == nil {
		return lastMsgInfo
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.tid, m.id, m.kind, m.author_agent,
		       COALESCE(a.agent_type, ''), COALESCE(a.user_id, mach.owner_user_id, 0),
		       CASE
		         WHEN a.id IS NULL THEN NULL
		         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
		         WHEN $2::bigint > 0 AND COALESCE(a.user_id, mach.owner_user_id) IS NOT NULL AND COALESCE(a.user_id, mach.owner_user_id) <> $2 THEN a.name
		         ELSE a.name || '@' || mach.name
		       END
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
	`, threadIDs, viewerUserID); err == nil {
		defer rows.Close()
		var rawLast []threadListRawLastMessage
		var foreignLastIDs []int64
		for rows.Next() {
			var r threadListRawLastMessage
			if err := rows.Scan(&r.tid, &r.mid, &r.kind, &r.agentID, &r.aType, &r.ownerID, &r.author); err != nil {
				continue
			}
			if r.isForeignAgent(viewerUserID) {
				if _, ok := agentsMap[*r.agentID]; !ok {
					foreignLastIDs = append(foreignLastIDs, *r.agentID)
				}
			}
			rawLast = append(rawLast, r)
		}
		extraPub := rt.resolvePublicAgentNames(ctx, foreignLastIDs, nil)
		for _, r := range rawLast {
			lastMsgInfo[r.tid] = threadListLastMessage{id: r.mid, kind: r.kind, author: r.visibleAuthor(viewerUserID, agentsMap, extraPub)}
		}
	}
	return lastMsgInfo
}

// loadThreadListGoalCounts loads the non-system message counts since each
// thread's goal review timestamp in one bulk pass.
func (rt *Router) loadThreadListGoalCounts(ctx context.Context, items []domain.ThreadDetail) map[int64]int {
	goalMsgsSince := make(map[int64]int)
	if rt.deps.DB == nil {
		return goalMsgsSince
	}
	goalThreadIDs := make([]int64, 0, len(items))
	goalReviewedAts := make([]time.Time, 0, len(items))
	for _, th := range items {
		if rev := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt); rev != nil {
			goalThreadIDs = append(goalThreadIDs, th.ID)
			goalReviewedAts = append(goalReviewedAts, *rev)
		}
	}
	if len(goalThreadIDs) > 0 {
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT g.tid, COUNT(m.id)::int
			FROM unnest($1::bigint[], $2::timestamptz[]) AS g(tid, since_at)
			LEFT JOIN messages m
			  ON m.thread_id = g.tid
			 AND m.created_at > g.since_at
			 AND m.kind <> 'system'
			 AND m.deleted_at IS NULL
			 AND m.archived_at IS NULL
			GROUP BY g.tid
		`, goalThreadIDs, goalReviewedAts); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid int64
				var c int
				if err := rows.Scan(&tid, &c); err == nil {
					goalMsgsSince[tid] = c
				}
			}
		}
	}
	return goalMsgsSince
}

// loadThreadListNextWakeups loads the next active wakeup per thread.
func (rt *Router) loadThreadListNextWakeups(ctx context.Context, threadIDs []int64) map[int64]threadNextWakeupResponse {
	nextWakeups := make(map[int64]threadNextWakeupResponse)
	if rt.deps.DB == nil {
		return nextWakeups
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
		       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
		FROM wakeups
		WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
		ORDER BY thread_id, next_fire_at ASC
	`, threadIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid int64
			var at time.Time
			var body string
			var recurring bool
			if err := rows.Scan(&tid, &at, &body, &recurring); err == nil {
				nextWakeups[tid] = threadNextWakeupResponse{
					At:        at.UTC().Format(time.RFC3339Nano),
					Body:      body,
					Recurring: recurring,
				}
			}
		}
	}
	return nextWakeups
}
