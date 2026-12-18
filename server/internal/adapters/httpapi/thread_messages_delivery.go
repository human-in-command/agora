package httpapi

import (
	"context"
	"strconv"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// humanMessage is one of the operator's messages whose delivery is followed.
type humanMessage struct {
	id          int64
	authorAgent int64
}

// receiptRow is how far a session has received a thread, from the point it reads from.
type receiptRow struct {
	upto      int64
	readsFrom int64
}

// loadMessageDelivery computes the delivery digest of the operator's own
// messages: whether each one was handed over, read, or is waiting for a busy
// recipient.
func (rt *Router) loadMessageDelivery(ctx context.Context, actor domain.Actor, threadID int64, page app.MessagePage, d *messagesPageData) {
	if actor.Kind == domain.ActorSession || actor.UserID <= 0 {
		return
	}
	humanMsgs := rt.loadRecentHumanMessages(ctx, threadID, actor.UserID)
	humanMsgs = appendPageHumanMessages(humanMsgs, page.Items, d.agentsMap)
	byAuthor := make(map[int64][]int64)
	for _, hm := range humanMsgs {
		byAuthor[hm.authorAgent] = append(byAuthor[hm.authorAgent], hm.id)
	}
	for authorID, mids := range byAuthor {
		receipts := rt.loadThreadReceipts(ctx, threadID, authorID)
		boxes := rt.loadRecipientBoxes(ctx, threadID, authorID)
		for _, mid := range mids {
			isRead := messageIsRead(mid, receipts)
			isDelivered, isBusy := messageDeliveryFlags(mid, isRead, boxes)
			d.delivery[strconv.FormatInt(mid, 10)] = messageDeliveryResponse{
				Busy:  isBusy,
				Lu:    isRead,
				Remis: isDelivered,
			}
		}
	}
}

// loadRecentHumanMessages loads the last messages written by the viewer's own
// human agents in the thread.
func (rt *Router) loadRecentHumanMessages(ctx context.Context, threadID, userID int64) []humanMessage {
	var humanMsgs []humanMessage
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT m.id, m.author_agent
			FROM messages m
			WHERE m.thread_id = $1
			  AND m.author_agent = ANY(ARRAY(SELECT id FROM agents WHERE user_id = $2 AND agent_type IN ('human', 'humain')))
			  AND m.deleted_at IS NULL AND m.archived_at IS NULL
			ORDER BY m.id DESC
			LIMIT 20
		`, threadID, userID)
	if err != nil {
		return nil
	}
	for rows.Next() {
		var hm humanMessage
		if err := rows.Scan(&hm.id, &hm.authorAgent); err == nil {
			humanMsgs = append(humanMsgs, hm)
		}
	}
	rows.Close()
	return humanMsgs
}

// appendPageHumanMessages adds the messages of the page written by a human
// agent that the recent messages did not already hold.
func appendPageHumanMessages(humanMsgs []humanMessage, items []domain.Message, agentsMap map[int64]agentIdentityRow) []humanMessage {
	seen := make(map[int64]struct{}, len(humanMsgs))
	for _, hm := range humanMsgs {
		seen[hm.id] = struct{}{}
	}
	for _, m := range items {
		if m.AuthorAgent == nil {
			continue
		}
		if _, already := seen[m.ID]; already {
			continue
		}
		if isHumanAgentType(agentsMap[*m.AuthorAgent].AgentType) {
			humanMsgs = append(humanMsgs, humanMessage{id: m.ID, authorAgent: *m.AuthorAgent})
			seen[m.ID] = struct{}{}
		}
	}
	return humanMsgs
}

// loadThreadReceipts loads how far each other session has received the thread.
func (rt *Router) loadThreadReceipts(ctx context.Context, threadID, authorID int64) []receiptRow {
	var receipts []receiptRow
	rows, err := rt.deps.DB.Query(ctx, `SELECT r.received_upto, MIN(p.reads_from)
					FROM thread_receipts r
					JOIN sessions s ON s.id = r.session_id
					JOIN agents a ON a.id = s.agent_id AND a.agent_type NOT IN ('human', 'humain')
					JOIN thread_participants p ON p.thread_id = r.thread_id AND p.agent_id = s.agent_id
					  AND (p.session_id IS NULL OR p.session_id = r.session_id)
					WHERE r.thread_id = $1 AND s.agent_id <> $2
					GROUP BY r.session_id, r.received_upto
				`, threadID, authorID)
	if err != nil {
		return nil
	}
	for rows.Next() {
		var rr receiptRow
		if rows.Scan(&rr.upto, &rr.readsFrom) == nil {
			receipts = append(receipts, rr)
		}
	}
	rows.Close()
	return receipts
}

// loadRecipientBoxes loads the live sessions that receive the thread, with
// whether each is at work: a recipient at work reads the message later, said
// next to "delivered".
func (rt *Router) loadRecipientBoxes(ctx context.Context, threadID, authorID int64) []boxDelivery {
	var boxes []boxDelivery
	rows, err := rt.deps.DB.Query(ctx, `SELECT s.id, s.inbox_msg_cursor, MIN(p.reads_from)
					FROM sessions s
					JOIN agents a ON a.id = s.agent_id AND a.agent_type NOT IN ('human', 'humain')
					JOIN thread_participants p ON p.thread_id = $1 AND p.agent_id = s.agent_id
					  AND (p.session_id IS NULL OR p.session_id = s.id)
					WHERE s.ended_at IS NULL AND s.agent_id <> $2
					GROUP BY s.id, s.inbox_msg_cursor
				`, threadID, authorID)
	if err == nil {
		for rows.Next() {
			var br boxDelivery
			if rows.Scan(&br.sessionID, &br.boxUpto, &br.readsFrom) == nil {
				boxes = append(boxes, br)
			}
		}
		rows.Close()
	}
	if rt.deps.Orchestration == nil || len(boxes) == 0 {
		return boxes
	}
	sids := make([]int64, len(boxes))
	for i, br := range boxes {
		sids[i] = br.sessionID
	}
	presences := rt.deps.Orchestration.GetSessionPresences(ctx, sids)
	for i := range boxes {
		if p, ok := presences[boxes[i].sessionID]; ok {
			_, boxes[i].busy = buildSessionActivityView(time.Now().UTC(), nil, &p, nil)
		}
	}
	return boxes
}

// messageIsRead tells whether a session that reads the message has received it.
func messageIsRead(mid int64, receipts []receiptRow) bool {
	for _, rr := range receipts {
		if rr.upto >= mid && mid >= rr.readsFrom {
			return true
		}
	}
	return false
}
