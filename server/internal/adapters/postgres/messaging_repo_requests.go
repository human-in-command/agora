package postgres

// MessagingRepo requests: thread and personal request listings, request
// statuses and open human questions.

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (r *MessagingRepo) ListThreadRequests(ctx context.Context, threadID, readsFrom int64, state string, limit int, afterID, beforeID int64) ([]domain.Message, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax+1 {
		limit = apiv3.PageLimitMax + 1
	}
	onlyOpen := state == "" || state == "open"

	const baseWhere = `
		WHERE msg.thread_id = $1
		  AND msg.id >= $2
		  AND msg.kind = 'request'
		  AND msg.deleted_at IS NULL
		  AND msg.withdrawn_at IS NULL
		  AND (NOT $3::boolean OR EXISTS (
			SELECT 1 FROM request_statuses rs
			WHERE rs.message_id = msg.id AND rs.done_at IS NULL
		  ))
	`
	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM messages msg `+baseWhere, threadID, readsFrom, onlyOpen).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count requests in thread %d: %w", threadID, err)
	}

	orderClause := `ORDER BY msg.id ASC`
	if beforeID > 0 {
		orderClause = `ORDER BY msg.id DESC`
	}

	rows, err := q.Query(ctx, messageSelect+baseWhere+`
		  AND ($4::bigint = 0 OR msg.id > $4)
		  AND ($5::bigint = 0 OR msg.id < $5)
		`+orderClause+`
		LIMIT $6
	`, threadID, readsFrom, onlyOpen, afterID, beforeID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list requests in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.Message, 0)
	for rows.Next() {
		item, err := scanMessage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate requests: %w", err)
	}
	if beforeID > 0 && len(out) > 1 {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, total, nil
}

// countMyRequests runs the count side of the my-requests query.
func countMyRequests(ctx context.Context, q Querier, filter domain.MyRequestFilter, onlyOpen bool, teamIDs []int64, baseWhere string) (int, error) {
	var total int
	if err := q.QueryRow(ctx,
		`SELECT COUNT(*) FROM messages msg JOIN threads t ON t.id = msg.thread_id `+baseWhere,
		filter.AgentID, filter.SessionID, onlyOpen, filter.PlatformAdmin, filter.OwnerUserID, teamIDs,
	).Scan(&total); err != nil {
		return 0, fmt.Errorf("count my requests for agent %d: %w", filter.AgentID, err)
	}
	return total, nil
}

// scanMyRequestRows scans the my-requests rows with their thread labels.
func scanMyRequestRows(rows pgx.Rows) ([]domain.MyRequestItem, error) {
	out := make([]domain.MyRequestItem, 0)
	for rows.Next() {
		var (
			msg           domain.Message
			threadSubject string
			threadType    string
		)
		if err := rows.Scan(
			&msg.ID, &msg.ThreadID, &msg.OwnerUserID, &msg.TeamID, &msg.Kind,
			&msg.AuthorAgent, &msg.AuthorSession,
			&msg.AuthorName, &msg.AuthorMachine, &msg.AuthorCode,
			&msg.CausedByAgent, &msg.CausedBySession,
			&msg.Content, &msg.Summary,
			&msg.ReplyTo, &msg.ReplyToDefaulted,
			&msg.Event, &msg.EventData, &msg.Display,
			&msg.CreatedAt, &msg.DeletedAt, &msg.DeletedBy, &msg.DeletedReason,
			&msg.ArchivedAt, &msg.WithdrawnAt, &msg.WithdrawnReason,
			&threadSubject, &threadType,
		); err != nil {
			return nil, fmt.Errorf("scan my request: %w", err)
		}
		out = append(out, domain.MyRequestItem{
			Message:       msg,
			ThreadSubject: threadSubject,
			ThreadType:    threadType,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate my requests: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) ListMyRequests(ctx context.Context, filter domain.MyRequestFilter) ([]domain.MyRequestItem, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	limit := filter.Limit
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax+1 {
		limit = apiv3.PageLimitMax + 1
	}
	teamIDs := filter.TeamIDs
	if teamIDs == nil {
		teamIDs = []int64{}
	}
	onlyOpen := filter.State == "" || filter.State == "open"

	const baseFrom = `
		FROM messages msg
		JOIN threads t ON t.id = msg.thread_id
		LEFT JOIN agents a ON a.id = msg.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = msg.author_session
	`
	const baseWhere = `
		WHERE msg.kind = 'request'
		  AND EXISTS (
			SELECT 1 FROM request_statuses rs
			WHERE rs.message_id = msg.id
			  AND rs.agent_id = $1
			  AND (rs.session_id IS NULL OR ($2::bigint IS NOT NULL AND rs.session_id = $2))
			  AND (NOT $3::boolean OR rs.done_at IS NULL)
		  )
		  AND (
			NOT $3::boolean OR (
				msg.deleted_at IS NULL
				AND msg.withdrawn_at IS NULL
				AND t.state = 'open'
			)
		  )
		  AND (
			(t.scope = 'personal' AND t.owner_user_id = $5)
			OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
				(COALESCE(t.team_visibility, 'team') = 'team' AND ($4::boolean OR t.team_id = ANY($6::bigint[])))
				OR EXISTS (
					SELECT 1 FROM thread_participants tp
					WHERE tp.thread_id = t.id
					  AND tp.agent_id = $1
					  AND (tp.session_id IS NULL OR ($2::bigint IS NOT NULL AND tp.session_id = $2))
				)
			))
		  )
	`

	total, err := countMyRequests(ctx, q, filter, onlyOpen, teamIDs, baseWhere)
	if err != nil {
		return nil, 0, err
	}

	orderClause := `ORDER BY msg.id ASC`
	if filter.BeforeID > 0 {
		orderClause = `ORDER BY msg.id DESC`
	}

	const selectCols = `
		SELECT msg.id, msg.thread_id, msg.owner_user_id, msg.team_id, msg.kind,
		       msg.author_agent, msg.author_session,
		       COALESCE(a.name, ''),
		       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN 'agora' ELSE m.name END, ''),
		       COALESCE(s.code, ''),
		       msg.caused_by_agent, msg.caused_by_session,
		       msg.content, COALESCE(msg.summary, ''),
		       msg.reply_to, msg.reply_to_defaulted,
		       COALESCE(msg.event, ''), msg.event_data, COALESCE(msg.display, ''),
		       msg.created_at, msg.deleted_at, COALESCE(msg.deleted_by, ''), COALESCE(msg.deleted_reason, ''),
		       msg.archived_at, msg.withdrawn_at, COALESCE(msg.withdrawn_reason, ''),
		       t.subject, t.type
	`

	rows, err := q.Query(ctx, selectCols+baseFrom+baseWhere+`
		  AND ($7::bigint = 0 OR msg.id > $7)
		  AND ($8::bigint = 0 OR msg.id < $8)
		`+orderClause+`
		LIMIT $9
	`, filter.AgentID, filter.SessionID, onlyOpen, filter.PlatformAdmin, filter.OwnerUserID, teamIDs,
		filter.AfterID, filter.BeforeID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list my requests for agent %d: %w", filter.AgentID, err)
	}
	defer rows.Close()

	out, err := scanMyRequestRows(rows)
	if err != nil {
		return nil, 0, err
	}
	if filter.BeforeID > 0 && len(out) > 1 {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, total, nil
}

func (r *MessagingRepo) CreateRequestStatus(ctx context.Context, rs domain.RequestStatus) (domain.RequestStatus, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.RequestStatus
	err := q.QueryRow(ctx, `
		INSERT INTO request_statuses (message_id, agent_id, session_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (message_id, agent_id, COALESCE(session_id, 0)) DO UPDATE
		SET message_id = EXCLUDED.message_id
		RETURNING id, message_id, agent_id, session_id, received_at, received_mode,
		          received_session, started_at, eta_minutes, done_at, result
	`, rs.MessageID, rs.AgentID, rs.SessionID).Scan(
		&out.ID, &out.MessageID, &out.AgentID, &out.SessionID,
		&out.ReceivedAt, scanOptString(&out.ReceivedMode),
		&out.ReceivedSession, &out.StartedAt, &out.ETAMinutes, &out.DoneAt,
		scanOptString(&out.Result),
	)
	if err != nil {
		return domain.RequestStatus{}, fmt.Errorf("create request status for message %d: %w", rs.MessageID, err)
	}
	return out, nil
}

func (r *MessagingRepo) ListRequestStatusesByMessages(ctx context.Context, messageIDs []int64) (map[int64][]domain.RequestStatus, error) {
	out := make(map[int64][]domain.RequestStatus)
	if len(messageIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT rs.id, rs.message_id, rs.agent_id, rs.session_id,
		       a.name, m.name, COALESCE(s.code, ''),
		       rs.received_at, COALESCE(rs.received_mode, ''), rs.received_session,
		       rs.started_at, rs.eta_minutes, rs.done_at, COALESCE(rs.result, '')
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = rs.session_id
		WHERE rs.message_id = ANY($1::bigint[])
		ORDER BY rs.id ASC
	`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list request statuses: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var rs domain.RequestStatus
		if err := rows.Scan(
			&rs.ID, &rs.MessageID, &rs.AgentID, &rs.SessionID,
			&rs.AgentName, &rs.MachineName, &rs.SessionCode,
			&rs.ReceivedAt, &rs.ReceivedMode, &rs.ReceivedSession,
			&rs.StartedAt, &rs.ETAMinutes, &rs.DoneAt, &rs.Result,
		); err != nil {
			return nil, fmt.Errorf("scan request status: %w", err)
		}
		out[rs.MessageID] = append(out[rs.MessageID], rs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate request statuses: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) GetRequestStatusForActor(ctx context.Context, messageID, agentID int64, sessionID *int64) (domain.RequestStatus, error) {
	q := QuerierFromContext(ctx, r.pool)
	var rs domain.RequestStatus
	err := q.QueryRow(ctx, `
		SELECT rs.id, rs.message_id, rs.agent_id, rs.session_id,
		       a.name, m.name, COALESCE(s.code, ''),
		       rs.received_at, COALESCE(rs.received_mode, ''), rs.received_session,
		       rs.started_at, rs.eta_minutes, rs.done_at, COALESCE(rs.result, '')
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = rs.session_id
		WHERE rs.message_id = $1
		  AND rs.agent_id = $2
		  AND (rs.session_id IS NULL OR ($3::bigint IS NOT NULL AND rs.session_id = $3))
		ORDER BY (rs.session_id IS NOT NULL) DESC, rs.id ASC
		LIMIT 1
	`, messageID, agentID, sessionID).Scan(
		&rs.ID, &rs.MessageID, &rs.AgentID, &rs.SessionID,
		&rs.AgentName, &rs.MachineName, &rs.SessionCode,
		&rs.ReceivedAt, &rs.ReceivedMode, &rs.ReceivedSession,
		&rs.StartedAt, &rs.ETAMinutes, &rs.DoneAt, &rs.Result,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RequestStatus{}, domain.ErrNotFound
		}
		return domain.RequestStatus{}, fmt.Errorf("get request status (%d, %d): %w", messageID, agentID, err)
	}
	return rs, nil
}

func (r *MessagingRepo) UpdateRequestStatus(ctx context.Context, id int64, startedAt *time.Time, etaMinutes *int, doneAt *time.Time, result *string) (domain.RequestStatus, error) {
	q := QuerierFromContext(ctx, r.pool)
	var rs domain.RequestStatus
	err := q.QueryRow(ctx, `
		UPDATE request_statuses
		SET started_at = COALESCE(started_at, $2),
		    eta_minutes = COALESCE($3, eta_minutes),
		    done_at = COALESCE($4, done_at),
		    result = COALESCE($5, result)
		WHERE id = $1
		RETURNING id, message_id, agent_id, session_id,
		          received_at, COALESCE(received_mode, ''), received_session,
		          started_at, eta_minutes, done_at, COALESCE(result, '')
	`, id, startedAt, etaMinutes, doneAt, result).Scan(
		&rs.ID, &rs.MessageID, &rs.AgentID, &rs.SessionID,
		&rs.ReceivedAt, &rs.ReceivedMode, &rs.ReceivedSession,
		&rs.StartedAt, &rs.ETAMinutes, &rs.DoneAt, &rs.Result,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.RequestStatus{}, domain.ErrNotFound
		}
		return domain.RequestStatus{}, fmt.Errorf("update request status %d: %w", id, err)
	}
	return rs, nil
}

func (r *MessagingRepo) CountPendingRequests(ctx context.Context, threadID int64) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var count int
	err := q.QueryRow(ctx, `
		SELECT COUNT(DISTINCT msg.id)
		FROM messages msg
		JOIN request_statuses rs ON rs.message_id = msg.id
		WHERE msg.thread_id = $1
		  AND msg.kind = 'request'
		  AND msg.deleted_at IS NULL
		  AND msg.withdrawn_at IS NULL
		  AND rs.done_at IS NULL
	`, threadID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count pending requests in thread %d: %w", threadID, err)
	}
	return count, nil
}

func (r *MessagingRepo) ListOpenHumanQuestions(ctx context.Context, threadID int64, humanAgentIDs []int64) ([]domain.OpenHumanQuestion, error) {
	if len(humanAgentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT m.id,
		       COALESCE(
		           CASE
		               WHEN aa.agent_type IN ('human', 'humain') THEN aa.name || '@agora'
		               WHEN am.name IS NOT NULL THEN aa.name || '@' || am.name
		               ELSE aa.name
		           END,
		           'an agent'
		       ) AS author_handle,
		       COALESCE(m.summary, ''),
		       COALESCE(m.content, ''),
		       m.created_at
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id
		LEFT JOIN agents aa ON aa.id = m.author_agent
		LEFT JOIN machines am ON am.id = aa.machine_id
		WHERE m.thread_id = $1
		  AND m.kind = 'request'
		  AND m.withdrawn_at IS NULL
		  AND m.answered_at IS NULL
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND rs.done_at IS NULL
		  AND rs.agent_id = ANY($2::bigint[])
		ORDER BY m.id ASC
	`, threadID, humanAgentIDs)
	if err != nil {
		return nil, fmt.Errorf("list open human questions for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.OpenHumanQuestion, 0)
	for rows.Next() {
		var (
			item    domain.OpenHumanQuestion
			content string
		)
		if err := rows.Scan(&item.ID, &item.AuthorHandle, &item.Summary, &content, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan open human question: %w", err)
		}
		raw := strings.TrimSpace(item.Summary)
		if raw == "" {
			raw = strings.TrimSpace(content)
		}
		raw = strings.ReplaceAll(raw, "\n", " ")
		runes := []rune(raw)
		if len(runes) > 100 {
			item.Excerpt = string(runes[:100]) + "…"
		} else {
			item.Excerpt = raw
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open human questions: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) MarkRequestStatusesReceived(ctx context.Context, agentID, sessionID int64, messageIDs []int64, mode string, at time.Time) error {
	if len(messageIDs) == 0 || agentID <= 0 || sessionID <= 0 {
		return nil
	}
	if mode != "push" && mode != "poll" {
		mode = "poll"
	}
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE request_statuses
		SET received_at = $1,
		    received_mode = $2,
		    received_session = $3
		WHERE agent_id = $4
		  AND (session_id IS NULL OR session_id = $3)
		  AND received_at IS NULL
		  AND message_id = ANY($5::bigint[])
	`, at, mode, sessionID, agentID, messageIDs)
	if err != nil {
		return fmt.Errorf("mark request statuses received: %w", err)
	}
	return nil
}
