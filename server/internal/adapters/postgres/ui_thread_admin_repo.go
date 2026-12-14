package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UIThreadAdminRepository = (*UIRepo)(nil)

// GetUIThreadForAdmin loads a thread visible to userID for operator lifecycle
// checks, or returns domain.ErrNotFound when missing or not visible.
func (r *UIRepo) GetUIThreadForAdmin(ctx context.Context, userID, threadID int64) (ports.UIAdminThreadMeta, error) {
	var m ports.UIAdminThreadMeta
	err := r.q(ctx).QueryRow(ctx, `
		SELECT t.id, t.subject, t.goal, t.state, t.scope, t.owner_user_id,
		       t.team_id, t.team_visibility, t.access, t.created_by
		FROM threads t
		WHERE t.id = $2
		  AND `+uiUserSeesThreadSQL,
		userID, threadID,
	).Scan(
		&m.ID, &m.Subject, &m.Goal, &m.State, &m.Scope,
		&m.OwnerUserID, &m.TeamID, &m.TeamVisibility, &m.Access, &m.CreatedBy,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIAdminThreadMeta{}, domain.ErrNotFound
		}
		return ports.UIAdminThreadMeta{}, fmt.Errorf("load ui thread %d for admin: %w", threadID, err)
	}
	return m, nil
}

// IsUIThreadTeamOperable reports whether userID is a non-guest member of teamID.
func (r *UIRepo) IsUIThreadTeamOperable(ctx context.Context, teamID, userID int64) (bool, error) {
	var isMember bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM team_members tm
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE tm.team_id = $1
			  AND tm.user_id = $2
			  AND COALESCE(mb.role, 'member') <> 'guest'
		)
	`, teamID, userID).Scan(&isMember)
	if err != nil {
		return false, fmt.Errorf("check team %d operability for user %d: %w", teamID, userID, err)
	}
	return isMember, nil
}

// ListUIThreadPendingRequests lists unresolved request recipients in threadID
// ordered deterministically by message ID and recipient status ID.
func (r *UIRepo) ListUIThreadPendingRequests(ctx context.Context, threadID int64) ([]ports.UIThreadPendingRecipientRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id,
		       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
		       COALESCE(s.code, '')
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id
		JOIN agents a ON a.id = rs.agent_id
		JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN sessions s ON s.id = rs.session_id
		WHERE m.thread_id = $1
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND rs.done_at IS NULL
		ORDER BY m.id ASC, rs.id ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list pending requests for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]ports.UIThreadPendingRecipientRow, 0)
	for rows.Next() {
		var row ports.UIThreadPendingRecipientRow
		if err := rows.Scan(&row.RequestID, &row.Handle, &row.SessionCode); err != nil {
			return nil, fmt.Errorf("scan pending request for thread %d: %w", threadID, err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending requests for thread %d: %w", threadID, err)
	}
	return out, nil
}

func insertUIAdminSystemMessage(
	ctx context.Context,
	q Querier,
	th ports.UIAdminThreadMeta,
	content, event string,
	eventDataJSON []byte,
	now time.Time,
) (int64, error) {
	var evPtr *string
	if event != "" {
		evPtr = &event
	}
	var msgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, content, evPtr, eventDataJSON, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert system message: %w", err)
	}
	if _, err := q.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, th.ID); err != nil {
		return 0, fmt.Errorf("update thread %d last message: %w", th.ID, err)
	}
	return msgID, nil
}

func readUIThreadStateForLostTransition(ctx context.Context, q Querier, threadID int64) (state string, notFound bool, err error) {
	err = q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, threadID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", true, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("re-read state of thread %d: %w", threadID, err)
	}
	return state, false, nil
}

// CloseUIThreadTx atomically closes an open thread, records its close system
// message, and writes the corresponding close decision.
func (r *UIRepo) CloseUIThreadTx(ctx context.Context, params ports.CloseUIThreadTxParams) (int64, string, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, "", false, fmt.Errorf("begin close thread %d: %w", params.Thread.ID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE threads
		SET state = 'closed', closed_at = $1, closed_by = $2, closed_reason = 'operator', conclusion = $3, last_activity_at = $1
		WHERE id = $4 AND state = 'open'
	`, params.Now, params.ClosedByAgentID, params.Conclusion, params.Thread.ID)
	if err != nil {
		return 0, "", false, fmt.Errorf("admin close thread %d: %w", params.Thread.ID, err)
	}
	if tag.RowsAffected() == 0 {
		state, notFound, readErr := readUIThreadStateForLostTransition(ctx, tx, params.Thread.ID)
		return 0, state, notFound, readErr
	}
	sysMsgID, err := insertUIAdminSystemMessage(ctx, tx, params.Thread, params.SystemContent, "closed", params.EventDataJSON, params.Now)
	if err != nil {
		return 0, "", false, fmt.Errorf("admin close thread %d: %w", params.Thread.ID, err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, message_id, created_at)
		VALUES ($1, 'close', $2, TRUE, $3, $4, $5)
	`, params.Thread.ID, params.DecisionText, params.ClosedByAgentID, sysMsgID, params.Now); err != nil {
		return 0, "", false, fmt.Errorf("admin close thread %d: %w", params.Thread.ID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, "", false, fmt.Errorf("commit close thread %d: %w", params.Thread.ID, err)
	}
	return sysMsgID, "", false, nil
}

// ReopenUIThreadTx atomically reopens a closed thread and records its reopen
// system message.
func (r *UIRepo) ReopenUIThreadTx(ctx context.Context, params ports.ReopenUIThreadTxParams) (int64, string, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, "", false, fmt.Errorf("begin reopen thread %d: %w", params.Thread.ID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE threads
		SET state = 'open', closed_at = NULL, closed_by = NULL, closed_reason = NULL, reopened_at = $1, last_activity_at = $1
		WHERE id = $2 AND state = 'closed'
	`, params.Now, params.Thread.ID)
	if err != nil {
		return 0, "", false, fmt.Errorf("admin reopen thread %d: %w", params.Thread.ID, err)
	}
	if tag.RowsAffected() == 0 {
		state, notFound, readErr := readUIThreadStateForLostTransition(ctx, tx, params.Thread.ID)
		return 0, state, notFound, readErr
	}
	sysMsgID, err := insertUIAdminSystemMessage(ctx, tx, params.Thread, params.SystemContent, "reopened", params.EventDataJSON, params.Now)
	if err != nil {
		return 0, "", false, fmt.Errorf("admin reopen thread %d: %w", params.Thread.ID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, "", false, fmt.Errorf("commit reopen thread %d: %w", params.Thread.ID, err)
	}
	return sysMsgID, "", false, nil
}

// RenameUIThread updates the thread subject and inserts a renamed system message.
func (r *UIRepo) RenameUIThread(ctx context.Context, params ports.RenameUIThreadParams) (int64, error) {
	if _, err := r.q(ctx).Exec(ctx, `UPDATE threads SET subject = $1 WHERE id = $2`, params.NewSubject, params.Thread.ID); err != nil {
		return 0, fmt.Errorf("admin rename thread %d: %w", params.Thread.ID, err)
	}
	sysMsgID, err := insertUIAdminSystemMessage(ctx, r.q(ctx), params.Thread, params.SystemContent, "renamed", params.EventDataJSON, params.Now)
	if err != nil {
		return 0, fmt.Errorf("admin rename thread %d: %w", params.Thread.ID, err)
	}
	return sysMsgID, nil
}
