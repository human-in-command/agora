package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// handoffDocDateLabel formats a document/deck date for the successor inventory
// ("02/01 15:04" UTC, like message time labels). Empty when unknown.
func handoffDocDateLabel(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format("02/01 15:04")
}

// ListHandoffDecisions returns durable decisions visible from the session's thread read boundary.
func (r *OrchestrationRepo) ListHandoffDecisions(ctx context.Context, sessionID int64, threadIDs []int64) (map[int64][]domain.HandoffDecision, error) {
	out := make(map[int64][]domain.HandoffDecision)
	if len(threadIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT d.thread_id, d.message_id, d.kind, d.text, COALESCE(a.name, '?'), d.said_by_human, d.created_at
		FROM decisions d
		LEFT JOIN agents a ON a.id = d.author_agent
		WHERE d.thread_id = ANY($1::bigint[])
		  AND (d.kind IN ('decision', 'mandate') OR d.said_by_human = TRUE)
		  AND (d.message_id IS NULL OR d.message_id >= COALESCE((
		      SELECT tp.reads_from FROM thread_participants tp
		      WHERE tp.thread_id = d.thread_id AND tp.session_id = $2
		      ORDER BY tp.id DESC LIMIT 1
		  ), 0))
		ORDER BY d.thread_id, d.created_at, d.id
	`, threadIDs, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list durable handoff decisions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var threadID int64
		var item domain.HandoffDecision
		var messageID *int64
		var created time.Time
		if err := rows.Scan(&threadID, &messageID, &item.Kind, &item.Text, &item.Author, &item.SaidByHuman, &created); err != nil {
			return nil, fmt.Errorf("scan durable handoff decision: %w", err)
		}
		if messageID != nil {
			item.MessageID = *messageID
		}
		item.TimeLabel = created.UTC().Format("02/01 15:04")
		out[threadID] = append(out[threadID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate durable handoff decisions: %w", err)
	}
	return out, nil
}

// ResolveHandoffOriginalContext walks predecessor sessions to the first non-handoff spawn.
func (r *OrchestrationRepo) ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error) {
	q := QuerierFromContext(ctx, r.pool)
	for depth := 0; sessionID > 0 && depth < 100; depth++ {
		action, err := r.GetSessionLastSpawnAction(ctx, sessionID)
		if err != nil {
			return "", "", err
		}
		if action == nil || len(action.Parameters) == 0 {
			return "", "", nil
		}
		var params map[string]any
		if err := json.Unmarshal(action.Parameters, &params); err != nil {
			return "", "", fmt.Errorf("decode spawn context for session %d: %w", sessionID, err)
		}
		role, _ := params["original_role"].(string)
		brief, _ := params["original_brief"].(string)
		if strings.TrimSpace(role) != "" || strings.TrimSpace(brief) != "" {
			return strings.TrimSpace(role), strings.TrimSpace(brief), nil
		}
		handoffID := 0
		switch value := params["handoff_id"].(type) {
		case float64:
			handoffID = int(value)
		case int64:
			handoffID = int(value)
		}
		if handoffID == 0 {
			role, _ = params["role"].(string)
			brief, _ = params["brief"].(string)
			return strings.TrimSpace(role), strings.TrimSpace(brief), nil
		}
		if err := q.QueryRow(ctx, `SELECT session_id FROM handoffs WHERE id = $1`, handoffID).Scan(&sessionID); err != nil {
			return "", "", fmt.Errorf("resolve predecessor for handoff %d: %w", handoffID, err)
		}
	}
	return "", "", nil
}

// ListRecentThreadMessages fetches the latest perThread non-system, non-deleted
// messages for each thread, ordered oldest-to-newest within each thread.
func (r *OrchestrationRepo) ListRecentThreadMessages(
	ctx context.Context,
	sessionID int64,
	threadIDs []int64,
	perThread int,
) (map[int64][]domain.HandoffRecentMessage, error) {
	if len(threadIDs) == 0 || perThread <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	limit := len(threadIDs)
	if domain.HandoffLastThreadsMax > 0 && limit > domain.HandoffLastThreadsMax+1 {
		limit = domain.HandoffLastThreadsMax + 1
	}
	out := make(map[int64][]domain.HandoffRecentMessage, limit)
	for _, tid := range threadIDs[:limit] {
		msgs, err := listRecentMessagesForThread(ctx, q, tid, sessionID, perThread)
		if err != nil {
			return nil, err
		}
		if len(msgs) == 0 {
			continue
		}
		attachRecentMessageFiles(ctx, q, msgs)
		out[tid] = msgs
	}
	return out, nil
}

func listRecentMessagesForThread(
	ctx context.Context,
	q Querier,
	tid, sessionID int64,
	perThread int,
) ([]domain.HandoffRecentMessage, error) {
	rows, err := q.Query(ctx, `
		SELECT m.id, m.created_at, COALESCE(a.name, '?'), COALESCE(s.role, ''), m.content, COALESCE(a.agent_type, '')
		FROM messages m
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN sessions s ON s.id = m.author_session
		WHERE m.thread_id = $1
		  AND m.kind IN ('message', 'request')
		  AND m.deleted_at IS NULL
		  AND m.id >= COALESCE((
		      SELECT tp.reads_from FROM thread_participants tp
		      WHERE tp.thread_id = $1 AND tp.session_id = $3
		      ORDER BY tp.id DESC
		      LIMIT 1
		  ), 0)
		ORDER BY m.id DESC
		LIMIT $2
	`, tid, perThread, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list recent messages for thread %d: %w", tid, err)
	}
	defer rows.Close()

	var desc []domain.HandoffRecentMessage
	for rows.Next() {
		var (
			id        int64
			createdAt time.Time
			name      string
			role      string
			content   string
			agentType string
		)
		if err := rows.Scan(&id, &createdAt, &name, &role, &content, &agentType); err != nil {
			return nil, fmt.Errorf("scan recent message for thread %d: %w", tid, err)
		}
		author := name
		if strings.TrimSpace(role) != "" {
			author = fmt.Sprintf(`%s "%s"`, name, strings.TrimSpace(role))
		}
		desc = append(desc, domain.HandoffRecentMessage{
			ID:        id,
			TimeLabel: createdAt.UTC().Format("02/01 15:04"),
			Author:    author,
			Text:      content,
			IsHuman:   strings.EqualFold(agentType, "human"),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent messages for thread %d: %w", tid, err)
	}

	// Reverse to oldest-to-newest.
	for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
		desc[i], desc[j] = desc[j], desc[i]
	}
	return desc, nil
}

func attachRecentMessageFiles(ctx context.Context, q Querier, msgs []domain.HandoffRecentMessage) {
	msgIDs := make([]int64, len(msgs))
	for i := range msgs {
		msgIDs[i] = msgs[i].ID
	}
	fRows, fErr := q.Query(ctx, `
		SELECT src.message_id, att.id, att.name, att.content_type, att.size_bytes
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
		WHERE att.archived_at IS NULL
		ORDER BY src.message_id ASC, src.position ASC, att.id ASC
	`, msgIDs)
	if fErr != nil {
		return
	}
	defer fRows.Close()

	byMsg := make(map[int64][]domain.HandoffAttachment)
	for fRows.Next() {
		var (
			mid int64
			att domain.HandoffAttachment
		)
		if fRows.Scan(&mid, &att.ID, &att.Name, &att.ContentType, &att.SizeBytes) != nil {
			continue
		}
		m := mid
		att.MessageID = &m
		byMsg[mid] = append(byMsg[mid], att)
	}
	for i := range msgs {
		if atts := byMsg[msgs[i].ID]; len(atts) > 0 {
			msgs[i].Attachments = atts
		}
	}
}

// ListHandoffDecisions delegates to OrchestrationRepo for rescue instructions.
func (r *WorkerRepo) ListHandoffDecisions(ctx context.Context, sessionID int64, threadIDs []int64) (map[int64][]domain.HandoffDecision, error) {
	return (&OrchestrationRepo{pool: r.pool}).ListHandoffDecisions(ctx, sessionID, threadIDs)
}

// ResolveHandoffOriginalContext delegates lineage lookup for rescue instructions.
func (r *WorkerRepo) ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error) {
	return (&OrchestrationRepo{pool: r.pool}).ResolveHandoffOriginalContext(ctx, sessionID)
}
