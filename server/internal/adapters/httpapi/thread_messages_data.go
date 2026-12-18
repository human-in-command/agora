package httpapi

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"agora/server/internal/domain"
)

// loadMessageThreadAgents adds the thread's participants, pending invite
// targets and reactors to agentIDSet, so participants and reactions always
// have public names resolved for foreign agents, and returns the thread's team.
func (rt *Router) loadMessageThreadAgents(ctx context.Context, threadID int64, agentIDSet map[int64]struct{}) int64 {
	var msgThreadTeamID int64
	if rt.deps.DB != nil && threadID > 0 {
		var tidPtr *int64
		if rt.deps.DB.QueryRow(ctx, `SELECT team_id FROM threads WHERE id = $1`, threadID).Scan(&tidPtr) == nil && tidPtr != nil && *tidPtr > 0 {
			msgThreadTeamID = *tidPtr
		}
		if pRows, pErr := rt.deps.DB.Query(ctx, `
			SELECT agent_id FROM thread_participants WHERE thread_id = $1
			UNION
			SELECT target_agent_id FROM pending_agent_invites WHERE thread_id = $1
			UNION
			SELECT agent_id FROM reactions WHERE thread_id = $1
		`, threadID); pErr == nil {
			for pRows.Next() {
				var aid int64
				if pRows.Scan(&aid) == nil && aid > 0 {
					agentIDSet[aid] = struct{}{}
				}
			}
			pRows.Close()
		}
	}
	return msgThreadTeamID
}

// loadMessageThreadTeamName loads the name of the team of a team-scoped thread.
func (rt *Router) loadMessageThreadTeamName(ctx context.Context, threadID int64) string {
	var threadTeamName string
	if rt.deps.DB != nil && threadID > 0 {
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COALESCE(tm.name, '')
			FROM threads t
			LEFT JOIN teams tm ON tm.id = t.team_id
			WHERE t.id = $1 AND t.scope = 'team'
		`, threadID).Scan(&threadTeamName)
	}
	return threadTeamName
}

// loadMessageAttachments loads the attachment of each message.
func (rt *Router) loadMessageAttachments(ctx context.Context, msgIDs []int64, d *messagesPageData) {
	attachmentsByMsg := d.attachmentsByMsg
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT att.id, att.message_id, att.name, att.content_type, att.size_bytes, att.archived_at,
		       (SELECT b.deck_id FROM blocks b WHERE b.thread_id = att.thread_id AND b.attachment_id = att.id ORDER BY b.id ASC LIMIT 1) AS deck_id
		FROM attachments att
		WHERE att.message_id = ANY($1::bigint[])
	`, msgIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var attID, msgID, sizeBytes int64
			var attName, attType string
			var archivedAt *time.Time
			var deckID *int64
			if err := rows.Scan(&attID, &msgID, &attName, &attType, &sizeBytes, &archivedAt, &deckID); err == nil {
				attachmentsByMsg[msgID] = messageAttachmentResponse{
					Archived: archivedAt != nil,
					DeckID:   deckID,
					ID:       attID,
					InDeck:   deckID != nil,
					Name:     attName,
					Size:     sizeBytes,
					Type:     attType,
				}
			}
		}
	}
}

// loadMessageFiles loads the files of each message, in order.
func (rt *Router) loadMessageFiles(ctx context.Context, msgIDs []int64, d *messagesPageData) {
	filesByMsg := d.filesByMsg
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT src.message_id, att.id, att.name, att.content_type, att.size_bytes, att.archived_at IS NOT NULL
		FROM (
			SELECT mf.message_id, mf.attachment_id, mf.position
			FROM message_files mf
			WHERE mf.message_id = ANY($1::bigint[])
			UNION ALL
			SELECT a.message_id, a.id AS attachment_id, 1000000 AS position
			FROM attachments a
			WHERE a.message_id = ANY($1::bigint[])
			  AND NOT EXISTS (
				SELECT 1 FROM message_files mf
				WHERE mf.message_id = a.message_id AND mf.attachment_id = a.id
			  )
		) src
		JOIN attachments att ON att.id = src.attachment_id
		ORDER BY src.message_id ASC, src.position ASC, att.id ASC
	`, msgIDs); err == nil {
		defer rows.Close()
		for rows.Next() {
			var msgID, attID, sizeBytes int64
			var attName, attType string
			var archived bool
			if err := rows.Scan(&msgID, &attID, &attName, &attType, &sizeBytes, &archived); err == nil {
				filesByMsg[msgID] = append(filesByMsg[msgID], messageFileResponse{
					Archived:    archived,
					ContentType: attType,
					ID:          attID,
					Name:        attName,
					SizeBytes:   sizeBytes,
				})
			}
		}
	}
}

// messageExtraNeeds are the identities that the extras of a page name and the
// page's own identities lack.
type messageExtraNeeds struct {
	agents, sessions   []int64
	handles, bareNames []string
}

// decodeMessageExtraJSON decodes the JSON columns of a message's extras, with
// the empty defaults the wire shape needs.
func decodeMessageExtraJSON(ex *messageExtra, evRaw, secRaw, optRaw, evtRaw []byte) {
	if len(evRaw) > 0 {
		_ = json.Unmarshal(evRaw, &ex.evidence)
	}
	if ex.evidence == nil {
		ex.evidence = []any{}
	}
	if len(secRaw) > 0 {
		_ = json.Unmarshal(secRaw, &ex.secretLike)
	}
	if ex.secretLike == nil {
		ex.secretLike = []any{}
	}
	if len(optRaw) > 0 {
		var parsed any
		if json.Unmarshal(optRaw, &parsed) == nil {
			ex.options = parsed
		}
	}
	if len(evtRaw) > 0 {
		ex.eventDataRaw = append([]byte(nil), evtRaw...)
		var parsed any
		if json.Unmarshal(evtRaw, &parsed) == nil {
			ex.eventData = parsed
		}
	}
}

// addExtra notes the agents and sessions that a message's extras name (its
// event data, the agent and session it is addressed to) and the page lacks.
func (n *messageExtraNeeds) addExtra(ex messageExtra, d *messagesPageData) {
	if len(ex.eventDataRaw) > 0 {
		eRefs := domain.ExtractSystemEventAgentRefs(ex.eventDataRaw, "")
		for _, aid := range eRefs.AgentIDs {
			if _, ok := d.agentsMap[aid]; !ok {
				n.agents = append(n.agents, aid)
			}
		}
		n.handles = append(n.handles, eRefs.Handles...)
		n.bareNames = append(n.bareNames, eRefs.BareNames...)
	}
	if ex.forAgent != nil && *ex.forAgent > 0 {
		if _, ok := d.agentsMap[*ex.forAgent]; !ok {
			n.agents = append(n.agents, *ex.forAgent)
		}
	}
	if ex.forSession != nil && *ex.forSession > 0 {
		if _, ok := d.sessMap[*ex.forSession]; !ok {
			n.sessions = append(n.sessions, *ex.forSession)
		}
	}
}

// loadMessageExtras loads what the messages carry beyond the page read, and
// the identities of the agents and sessions it names that the page did not.
func (rt *Router) loadMessageExtras(ctx context.Context, actor domain.Actor, threadID int64, msgIDs []int64, d *messagesPageData) {
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, reply_to_defaulted, evidence, secret_like, options, recommended,
		       deleted_at, deleted_by, deleted_reason, archived_at, archived_by,
		       withdrawn_at, for_agent, for_session, event_data, display
		FROM messages
		WHERE id = ANY($1::bigint[])
	`, msgIDs)
	if err != nil {
		return
	}
	defer rows.Close()
	var needs messageExtraNeeds
	for rows.Next() {
		var id int64
		var ex messageExtra
		var evRaw, secRaw, optRaw, evtRaw []byte
		if err := rows.Scan(
			&id, &ex.replyToDefaulted, &evRaw, &secRaw, &optRaw, &ex.recommended,
			&ex.deletedAt, &ex.deletedBy, &ex.deletedReason, &ex.hiddenAt, &ex.hiddenBy,
			&ex.withdrawnAt, &ex.forAgent, &ex.forSession, &evtRaw, &ex.display,
		); err != nil {
			continue
		}
		decodeMessageExtraJSON(&ex, evRaw, secRaw, optRaw, evtRaw)
		needs.addExtra(ex, d)
		d.extras[id] = ex
	}
	rows.Close()
	rt.loadExtraIdentities(ctx, actor, threadID, needs, d)
}

// loadExtraIdentities looks up the identities the extras named and the page
// lacked, and adds them to the page's.
func (rt *Router) loadExtraIdentities(ctx context.Context, actor domain.Actor, threadID int64, needs messageExtraNeeds, d *messagesPageData) {
	if len(needs.handles) > 0 || len(needs.bareNames) > 0 {
		for _, aid := range rt.resolveThreadAgentIDsByRefs(ctx, threadID, needs.handles, needs.bareNames) {
			if _, ok := d.agentsMap[aid]; !ok {
				needs.agents = append(needs.agents, aid)
			}
		}
	}
	if len(needs.agents) == 0 && len(needs.sessions) == 0 {
		return
	}
	moreAgents, moreSess := rt.lookupAgentIdentities(ctx, actor.UserID, needs.agents, needs.sessions)
	for k, v := range moreAgents {
		d.agentsMap[k] = v
	}
	for k, v := range moreSess {
		d.sessMap[k] = v
	}
}

// loadMessageSecrets loads the metadata of the secrets entrusted in the
// thread; never the plaintext.
func (rt *Router) loadMessageSecrets(ctx context.Context, threadID int64, d *messagesPageData) {
	secretsByMsg, secretsMap := d.secretsByMsg, d.secretsMap
	// Load entrusted secrets metadata for this thread (never exposes plaintext).
	if sRows, err := rt.deps.DB.Query(ctx, `
		SELECT message_id, recipient_count, received_count, erased_at, erased_reason, expires_at
		FROM secrets
		WHERE thread_id = $1
	`, threadID); err == nil {
		for sRows.Next() {
			var mid int64
			var recCnt, gotCnt int
			var erasedAt *time.Time
			var erasedReason *string
			var expiresAt time.Time
			if sRows.Scan(&mid, &recCnt, &gotCnt, &erasedAt, &erasedReason, &expiresAt) == nil {
				st := "pending"
				if erasedAt != nil {
					st = "erased"
				}
				sObj := messageSecretResponse{
					ErasedAt:   nullableTimeStr(erasedAt),
					ExpiresAt:  expiresAt.UTC().Format(time.RFC3339Nano),
					Reason:     erasedReason,
					Received:   gotCnt,
					Recipients: recCnt,
					State:      st,
				}
				secretsByMsg[mid] = sObj
				secretsMap[strconv.FormatInt(mid, 10)] = sObj
			}
		}
		sRows.Close()
	}
}

// loadThreadReactions fills, for operator views, the full-thread reactions
// map, so incremental polls (?after=) do not wipe existing reactions when the
// page is empty.
func (rt *Router) loadThreadReactions(ctx context.Context, actor domain.Actor, threadID int64, agentsMap map[int64]agentIdentityRow, reactionsMap map[string][]reactionGroupJSON) {
	if actor.Kind != domain.ActorSession && rt.deps.DB != nil {
		if rxRows, err := rt.deps.DB.Query(ctx, `
			SELECT rx.id, rx.message_id, rx.thread_id, rx.user_id, rx.agent_id, rx.session_id,
			       a.name, m.name, COALESCE(s.code, ''), rx.emoji, rx.created_at
			FROM reactions rx
			JOIN agents a ON a.id = rx.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = rx.session_id
			WHERE rx.thread_id = $1
			ORDER BY rx.created_at ASC, rx.id ASC
		`, threadID); err == nil {
			byMsg := make(map[int64][]domain.Reaction)
			for rxRows.Next() {
				var rx domain.Reaction
				if rxRows.Scan(
					&rx.ID, &rx.MessageID, &rx.ThreadID, &rx.UserID, &rx.AgentID, &rx.SessionID,
					&rx.AgentName, &rx.MachineName, &rx.SessionCode, &rx.Emoji, &rx.CreatedAt,
				) == nil {
					byMsg[rx.MessageID] = append(byMsg[rx.MessageID], rx)
				}
			}
			rxRows.Close()
			for mid, list := range byMsg {
				maskedRx := maskReactionsForViewer(list, actor.UserID, agentsMap)
				reactionsMap[strconv.FormatInt(mid, 10)] = reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor))
			}
		}
	}
}
