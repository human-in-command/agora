package postgres

import (
	"context"
	"fmt"
	"sort"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// notSilentSystemMessageSQL excludes silent system events (matching
// domain.IsSilentSystemEvent) from push delivery and pending inbox counts.
const notSilentSystemMessageSQL = `
		  AND (m.event IS NULL OR m.event <> 'waiting_turn')
		  AND NOT (
		      m.kind = 'system'
		      AND m.event_data IS NOT NULL
		      AND (
		          (m.event = 'renamed' AND m.event_data ?| ARRAY['session', 'access', 'acces'])
		          OR (m.event = 'document' AND m.event_data ?| ARRAY['files', 'fichiers', 'archive_doc', 'pin_doc', 'epingle_doc', 'version'])
		          OR (m.event = 'block_status' AND m.event_data ?| ARRAY['block', 'bloc', 'block_id'])
		          OR (m.event = 'block_remark' AND m.event_data ?| ARRAY['block', 'bloc', 'block_id'])
		          OR (m.event = 'document_remark' AND m.event_data ?| ARRAY['document', 'document_id'])
		          OR (m.event = 'effort' AND m.event_data ? 'session')
		          OR (m.event = 'end_warned' AND m.event_data ? 'session')
		          OR (m.event = 'waiting_turn' AND m.event_data ? 'session')
		          OR (m.event = 'goal' AND (m.event_data->>'confirmed' = 'true' OR m.event_data->>'reconfirme' = 'true'))
		          OR (m.event = 'invited' AND (
		              m.event_data ?| ARRAY[
		                  'successor', 'handoff', 'handoff_id', 'successor_session_id',
		                  'releve', 'provider', 'provider_label', 'provider_libelle'
		              ]
		              OR m.event_data->>'by' IN ('handoff', 'credit_exhausted')
		          ))
		      )
		  )
`

func (r *OrchestrationRepo) FetchUndeliveredItems(
	ctx context.Context,
	st domain.DeliverySessionState,
	afterMsgID, afterBCID int64,
	limit int,
) ([]domain.DeliveryItem, error) {
	if st.HeldAt != nil || st.Suspended || st.CreditPaused {
		return []domain.DeliveryItem{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)

	msgRows, err := q.Query(ctx, `
		SELECT m.id, m.thread_id, th.subject, m.kind, m.content, m.created_at,
		       COALESCE(aa.id, 0),
		       COALESCE(CASE WHEN aa.agent_type IN ('human', 'humain') THEN aa.name || '@agora' ELSE aa.name || '@' || am.name END, ''),
		       COALESCE(aa.name, ''),
		       COALESCE(aa.agent_type, ''),
		       COALESCE(aa.repo, ''),
		       COALESCE(asess.role, ''),
		       COALESCE(asess.code, ''),
		       COALESCE(aa.user_id, am.owner_user_id, 0),
		       COALESCE(NULLIF(au.display_name, ''), au.login, ''),
		       EXISTS (
		           SELECT 1 FROM request_statuses rs
		           WHERE rs.message_id = m.id
		             AND rs.agent_id = $1
		             AND (rs.session_id IS NULL OR rs.session_id = $2)
		       ) AS request_for_me,
		       COALESCE(m.caused_by_agent, 0),
		       COALESCE(m.event, ''),
		       m.event_data,
		       CASE WHEN m.reply_to IS NOT NULL AND NOT m.reply_to_defaulted THEN m.reply_to ELSE 0 END,
		       COALESCE(NOT m.reply_to_defaulted AND parent.kind = 'request' AND parent.answered_at IS NOT NULL, FALSE)
		FROM messages m
		JOIN threads th ON th.id = m.thread_id
		LEFT JOIN messages parent ON parent.id = m.reply_to
		LEFT JOIN agents aa ON aa.id = m.author_agent
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN users au ON au.id = COALESCE(aa.user_id, am.owner_user_id)
		LEFT JOIN sessions asess ON asess.id = m.author_session
		WHERE m.id > GREATEST(0::bigint, $3 - 200)
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_receipts tr
		      WHERE tr.session_id = $2
		        AND tr.thread_id = m.thread_id
		        AND tr.received_upto >= m.id
		  )
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		  AND COALESCE(m.author_session, 0) <> $2
		  AND COALESCE(m.caused_by_session, 0) <> $2
`+notSilentSystemMessageSQL+`
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = m.thread_id
		        AND tp.agent_id = $1
		        AND (tp.session_id IS NULL OR tp.session_id = $2)
		        AND m.id > tp.reads_from
		  )
		ORDER BY m.id ASC
		LIMIT $4
	`, st.AgentID, st.SessionID, afterMsgID, limit)
	if err != nil {
		return nil, fmt.Errorf("fetch undelivered messages for session %d: %w", st.SessionID, err)
	}

	type sysMsgMeta struct {
		causedByAgent int64
		event         string
		eventData     []byte
	}
	sysMetaByMsgID := make(map[int64]sysMsgMeta)

	msgItems := make([]domain.DeliveryItem, 0)
	for msgRows.Next() {
		var (
			it            domain.DeliveryItem
			causedByAgent int64
			event         string
			eventData     []byte
		)
		it.Kind = "message"
		if err := msgRows.Scan(
			&it.MessageID, &it.ThreadID, &it.ThreadSubject, &it.MessageKind,
			&it.Content, &it.CreatedAt, &it.AuthorAgentID, &it.AuthorHandle, &it.AuthorName,
			&it.AuthorType, &it.AuthorRepo, &it.AuthorRole, &it.AuthorCode,
			&it.AuthorOwnerUserID, &it.AuthorOwnerName, &it.RequestForMe,
			&causedByAgent, &event, &eventData,
			&it.ReplyTo, &it.AnsweredRequest,
		); err != nil {
			msgRows.Close()
			return nil, fmt.Errorf("scan undelivered message: %w", err)
		}
		it.IsRequest = it.MessageKind == domain.MessageKindRequest
		if it.MessageKind == domain.MessageKindSystem {
			it.Quiet = domain.IsQuietSystemEvent(event, eventData)
			sysMetaByMsgID[it.MessageID] = sysMsgMeta{
				causedByAgent: causedByAgent,
				event:         event,
				eventData:     eventData,
			}
		}
		msgItems = append(msgItems, it)
	}
	msgRows.Close()
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	annItems, err := r.fetchAnnouncementItems(ctx, q, st, afterMsgID, limit)
	if err != nil {
		return nil, err
	}
	if len(annItems) > 0 {
		msgItems = append(msgItems, annItems...)
		sort.SliceStable(msgItems, func(i, j int) bool { return msgItems[i].MessageID < msgItems[j].MessageID })
		if len(msgItems) > limit {
			msgItems = msgItems[:limit]
		}
	}

	if err := r.attachDeliverySecrets(ctx, q, st.SessionID, msgItems); err != nil {
		return nil, err
	}
	if err := r.attachDeliveryFiles(ctx, msgItems); err != nil {
		return nil, err
	}

	bcRows, err := q.Query(ctx, `
		SELECT b.id, COALESCE(b.thread_id, 0), COALESCE(th.subject, ''),
		       b.kind, b.line, b.created_at,
		       COALESCE(fa.id, 0),
		       COALESCE(CASE WHEN fa.agent_type IN ('human', 'humain') THEN fa.name || '@agora' ELSE fa.name || '@' || fm.name END, ''),
		       COALESCE(fa.name, ''),
		       COALESCE(fa.agent_type, ''),
		       COALESCE(fa.repo, ''),
		       COALESCE(fa.user_id, fm.owner_user_id, 0),
		       COALESCE(NULLIF(fu.display_name, ''), fu.login, '')
		FROM breadcrumbs b
		LEFT JOIN threads th ON th.id = b.thread_id
		LEFT JOIN agents fa ON fa.id = b.from_agent
		LEFT JOIN machines fm ON fm.id = fa.machine_id
		LEFT JOIN users fu ON fu.id = COALESCE(fa.user_id, fm.owner_user_id)
		WHERE (
		      b.id > $3
		      OR (
		          b.id > GREATEST(0::bigint, $3 - 200)
		          AND b.received_at IS NULL
		      )
		  )
		  AND b.to_agent = $1
		  AND (b.to_session IS NULL OR b.to_session = $2)
		  AND b.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		ORDER BY b.id ASC
		LIMIT $4
	`, st.AgentID, st.SessionID, afterBCID, limit)
	if err != nil {
		return nil, fmt.Errorf("fetch undelivered breadcrumbs for session %d: %w", st.SessionID, err)
	}

	bcItems := make([]domain.DeliveryItem, 0)
	for bcRows.Next() {
		var it domain.DeliveryItem
		it.Kind = "breadcrumb"
		if err := bcRows.Scan(
			&it.BreadcrumbID, &it.ThreadID, &it.ThreadSubject,
			&it.BreadcrumbKind, &it.Content, &it.CreatedAt,
			&it.AuthorAgentID, &it.AuthorHandle, &it.AuthorName, &it.AuthorType, &it.AuthorRepo,
			&it.AuthorOwnerUserID, &it.AuthorOwnerName,
		); err != nil {
			bcRows.Close()
			return nil, fmt.Errorf("scan undelivered breadcrumb: %w", err)
		}
		bcItems = append(bcItems, it)
	}
	bcRows.Close()
	if err := bcRows.Err(); err != nil {
		return nil, err
	}

	// Merge the two ID-ordered streams by timestamp without ever reordering two
	// messages or two breadcrumbs relative to their own primary key, so a limit
	// truncation can never skip a lower ID.
	items := make([]domain.DeliveryItem, 0, min(limit, len(msgItems)+len(bcItems)))
	mi, bi := 0, 0
	for len(items) < limit && (mi < len(msgItems) || bi < len(bcItems)) {
		if mi < len(msgItems) && (bi >= len(bcItems) || !bcItems[bi].CreatedAt.Before(msgItems[mi].CreatedAt)) {
			items = append(items, msgItems[mi])
			mi++
		} else {
			items = append(items, bcItems[bi])
			bi++
		}
	}

	items = domain.WithoutLoneQuietItems(items)

	recipientOwnerID := st.OwnerUserID
	if recipientOwnerID == 0 && len(items) > 0 {
		if st.MachineID > 0 {
			_ = q.QueryRow(ctx, `SELECT COALESCE(owner_user_id, 0) FROM machines WHERE id = $1`, st.MachineID).Scan(&recipientOwnerID)
		} else if st.AgentID > 0 {
			_ = q.QueryRow(ctx, `
				SELECT COALESCE(a.user_id, m.owner_user_id, 0)
				FROM agents a
				JOIN machines m ON m.id = a.machine_id
				WHERE a.id = $1
			`, st.AgentID).Scan(&recipientOwnerID)
		}
	}

	curMsg := afterMsgID
	curBC := afterBCID
	var (
		foreignAuthorIDs []int64
		sysIdxs          []int
		sysBatch         []systemMessageToSanitize
	)
	for i := range items {
		if items[i].Kind == "message" && items[i].MessageID > curMsg {
			curMsg = items[i].MessageID
		}
		if items[i].Kind == "breadcrumb" && items[i].BreadcrumbID > curBC {
			curBC = items[i].BreadcrumbID
		}
		items[i].Cursor = fmt.Sprintf("%d.%d", curMsg, curBC)
		if items[i].AuthorAgentID > 0 && !domain.IsHumanAgentType(items[i].AuthorType) && !domain.IsGuestAgentType(items[i].AuthorType) {
			if recipientOwnerID == 0 || (items[i].AuthorOwnerUserID > 0 && items[i].AuthorOwnerUserID != recipientOwnerID) {
				foreignAuthorIDs = append(foreignAuthorIDs, items[i].AuthorAgentID)
			}
		}
		if items[i].Kind == "message" && items[i].MessageKind == domain.MessageKindSystem {
			meta := sysMetaByMsgID[items[i].MessageID]
			sysIdxs = append(sysIdxs, i)
			sysBatch = append(sysBatch, systemMessageToSanitize{
				ThreadID:      items[i].ThreadID,
				CausedByAgent: meta.causedByAgent,
				Event:         meta.event,
				EventData:     meta.eventData,
				Content:       items[i].Content,
			})
		}
	}
	if len(foreignAuthorIDs) > 0 {
		pubNames := resolvePublicAgentNames(ctx, q, foreignAuthorIDs, nil)
		for i := range items {
			if pn, ok := pubNames[items[i].AuthorAgentID]; ok {
				items[i].AuthorPublicName = pn.Name
				items[i].AuthorPublicNameSource = pn.Source
				if items[i].AuthorOwnerName == "" {
					items[i].AuthorOwnerName = pn.Owner
				}
			}
		}
	}
	if len(sysBatch) > 0 && recipientOwnerID > 0 {
		sanitized := sanitizeSystemMessagesBatch(ctx, q, recipientOwnerID, false, sysBatch)
		for k, idx := range sysIdxs {
			items[idx].Content = sanitized[k]
		}
	}
	return items, nil
}

// attachDeliveryFiles sets the files of each message: a message may hold nothing else.
func (r *OrchestrationRepo) attachDeliveryFiles(ctx context.Context, items []domain.DeliveryItem) error {
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		if it.MessageKind != domain.MessageKindSystem {
			ids = append(ids, it.MessageID)
		}
	}
	files, err := NewMessagingRepo(r.pool).ListMessageFiles(ctx, ids)
	if err != nil {
		return err
	}
	for i := range items {
		for _, f := range files[items[i].MessageID] {
			if !f.Archived {
				items[i].Files = append(items[i].Files, f)
			}
		}
	}
	return nil
}

// attachDeliverySecrets marks messages that are secrets entrusted to the
// viewing session, with the sealed payload while it still exists.
func (r *OrchestrationRepo) attachDeliverySecrets(ctx context.Context, q Querier, sessionID int64, items []domain.DeliveryItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	idx := make(map[int64]int, len(items))
	for i := range items {
		ids = append(ids, items[i].MessageID)
		idx[items[i].MessageID] = i
	}
	rows, err := q.Query(ctx, `
		SELECT s.message_id, s.id, s.note, p.ciphertext, p.nonce, p.key_id
		FROM secrets s
		JOIN secret_recipients sr ON sr.secret_id = s.id AND sr.session_id = $2
		LEFT JOIN secret_plaintexts p ON p.secret_id = s.id AND s.erased_at IS NULL
		WHERE s.message_id = ANY($1) AND NOT s.for_human
	`, ids, sessionID)
	if err != nil {
		return fmt.Errorf("fetch delivery secrets for session %d: %w", sessionID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			msgID  int64
			ds     domain.DeliverySecret
			cipher []byte
			nonce  []byte
			keyID  *string
		)
		if err := rows.Scan(&msgID, &ds.SecretID, &ds.Note, &cipher, &nonce, &keyID); err != nil {
			return fmt.Errorf("scan delivery secret: %w", err)
		}
		if cipher != nil && keyID != nil {
			ds.HasPlaintext = true
			ds.Envelope = domain.SecretEnvelope{Ciphertext: cipher, Nonce: nonce, KeyID: *keyID}
		}
		if i, ok := idx[msgID]; ok {
			d := ds
			items[i].Secret = &d
		}
	}
	return rows.Err()
}

var _ ports.SecretReceiptRepository = (*OrchestrationRepo)(nil)

// MarkSecretsReceivedUpTo marks the session's pending human-to-agent secrets
// whose message is at or below the acknowledged cursor as received and erases
// the clear text once every recipient has received it.
func (r *OrchestrationRepo) MarkSecretsReceivedUpTo(ctx context.Context, sessionID, msgCursor int64, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH marked AS (
			UPDATE secret_recipients sr
			SET received_at = $3
			FROM secrets s
			WHERE sr.secret_id = s.id
			  AND sr.session_id = $1
			  AND sr.received_at IS NULL
			  AND NOT s.for_human
			  AND s.message_id <= $2
			RETURNING sr.secret_id
		),
		counted AS (
			UPDATE secrets s
			SET received_count = LEAST(s.recipient_count, s.received_count + 1)
			FROM marked m
			WHERE s.id = m.secret_id
			RETURNING s.id, s.received_count, s.recipient_count, s.erased_at
		)
		SELECT id FROM counted
		WHERE received_count >= recipient_count AND erased_at IS NULL
	`, sessionID, msgCursor, now)
	if err != nil {
		return nil, fmt.Errorf("mark secrets received for session %d: %w", sessionID, err)
	}
	var done []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan received secret: %w", err)
		}
		done = append(done, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range done {
		if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, id); err != nil {
			return nil, fmt.Errorf("erase secret plaintext %d: %w", id, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE secrets SET erased_at = $2, erased_reason = 'delivered'
			WHERE id = $1 AND erased_at IS NULL
		`, id, now); err != nil {
			return nil, fmt.Errorf("mark secret %d erased: %w", id, err)
		}
	}
	return done, nil
}

// fetchAnnouncementItems returns the team announcements the session must hear
// as an active listening liaison of the team, in threads where it does not
// participate (participants already receive them through participation). The
// listening state is re-checked on every delivery: an active availability,
// listening direction, held by this very session, in a team thread open to the
// whole team. Only announcements written since the session started, neither by
// its own agent, nor deleted, nor withdrawn.
func (r *OrchestrationRepo) fetchAnnouncementItems(
	ctx context.Context,
	q Querier,
	st domain.DeliverySessionState,
	afterMsgID int64,
	limit int,
) ([]domain.DeliveryItem, error) {
	rows, err := q.Query(ctx, `
		SELECT m.id, m.thread_id, th.subject, m.kind, m.content, m.created_at,
		       COALESCE(aa.id, 0),
		       COALESCE(CASE WHEN aa.agent_type IN ('human', 'humain') THEN aa.name || '@agora' ELSE aa.name || '@' || am.name END, ''),
		       COALESCE(aa.name, ''),
		       COALESCE(aa.agent_type, ''),
		       COALESCE(aa.repo, ''),
		       COALESCE(asess.role, ''),
		       COALESCE(asess.code, ''),
		       COALESCE(aa.user_id, am.owner_user_id, 0),
		       COALESCE(NULLIF(au.display_name, ''), au.login, '')
		FROM announcements an
		JOIN messages m ON m.id = an.message_id
		JOIN threads th ON th.id = m.thread_id
		LEFT JOIN agents aa ON aa.id = m.author_agent
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN users au ON au.id = COALESCE(aa.user_id, am.owner_user_id)
		LEFT JOIN sessions asess ON asess.id = m.author_session
		WHERE m.id > $3
		  AND m.created_at >= (SELECT s.started_at FROM sessions s WHERE s.id = $2)
		  AND COALESCE(m.author_agent, 0) <> $1
		  AND COALESCE(m.author_session, 0) <> $2
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND m.archived_at IS NULL
		  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		  AND th.state = 'open'
		  AND th.team_id = an.team_id
		  AND th.team_visibility = 'team'
		  AND EXISTS (
		      SELECT 1 FROM availabilities av
		      WHERE av.team_id = an.team_id
		        AND av.agent_id = $1
		        AND av.liaison_session_id = $2
		        AND av.revoked_at IS NULL
		        AND (av.expires_at IS NULL OR av.expires_at > now())
		        AND av.direction IN ('listen', 'both')
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = m.thread_id
		        AND tp.agent_id = $1
		        AND (tp.session_id IS NULL OR tp.session_id = $2)
		  )
		ORDER BY m.id ASC
		LIMIT $4
	`, st.AgentID, st.SessionID, afterMsgID, limit)
	if err != nil {
		return nil, fmt.Errorf("fetch announcements for session %d: %w", st.SessionID, err)
	}
	defer rows.Close()
	var out []domain.DeliveryItem
	for rows.Next() {
		var it domain.DeliveryItem
		it.Kind = "message"
		if err := rows.Scan(
			&it.MessageID, &it.ThreadID, &it.ThreadSubject, &it.MessageKind,
			&it.Content, &it.CreatedAt, &it.AuthorAgentID, &it.AuthorHandle, &it.AuthorName,
			&it.AuthorType, &it.AuthorRepo, &it.AuthorRole, &it.AuthorCode,
			&it.AuthorOwnerUserID, &it.AuthorOwnerName,
		); err != nil {
			return nil, fmt.Errorf("scan announcement: %w", err)
		}
		it.IsRequest = true
		it.RequestForMe = true
		out = append(out, it)
	}
	return out, rows.Err()
}
