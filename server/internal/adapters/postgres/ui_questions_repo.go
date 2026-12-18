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

var _ ports.UIQuestionsRepository = (*UIRepo)(nil)

// GetUIQuestionForAction loads a visible question message and its parent thread
// metadata for answer/close validation.
func (r *UIRepo) GetUIQuestionForAction(ctx context.Context, userID, requestID int64) (ports.UIQuestionActionRow, error) {
	var row ports.UIQuestionActionRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT m.thread_id, t.state, t.owner_user_id, t.team_id,
		       m.kind, m.answered_at, m.withdrawn_at, m.options
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		WHERE m.id = $2
		  AND m.deleted_at IS NULL
		  AND `+uiUserSeesThreadSQL,
		userID, requestID,
	).Scan(
		&row.ThreadID,
		&row.ThreadState,
		&row.ThreadOwnerUserID,
		&row.ThreadTeamID,
		&row.Kind,
		&row.AnsweredAt,
		&row.WithdrawnAt,
		&row.RawOptions,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIQuestionActionRow{}, domain.ErrNotFound
		}
		return ports.UIQuestionActionRow{}, fmt.Errorf("get ui question %d: %w", requestID, err)
	}
	return row, nil
}

// ResolveHumanRecipientForRequest returns the human agent ID and handle
// addressed by requestID for userID, or domain.ErrNotFound if not addressed.
func (r *UIRepo) ResolveHumanRecipientForRequest(ctx context.Context, userID, requestID int64) (int64, string, error) {
	var (
		agentID   int64
		agentName string
	)
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.id, a.name
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		WHERE rs.message_id = $1
		  AND a.agent_type IN ('human', 'humain')
		  AND COALESCE(a.user_id, m.owner_user_id) = $2
		ORDER BY rs.id ASC
		LIMIT 1
	`, requestID, userID).Scan(&agentID, &agentName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", domain.ErrNotFound
		}
		return 0, "", fmt.Errorf("resolve human recipient for request %d: %w", requestID, err)
	}
	return agentID, agentName + "@agora", nil
}

// AnswerUIQuestionTx atomically marks a question answered, resolves the human's
// request status, inserts the reply message, and updates thread activity.
func (r *UIRepo) AnswerUIQuestionTx(ctx context.Context, params ports.AnswerUIQuestionTxParams) (int64, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("begin answer ui question tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	updTag, err := tx.Exec(ctx, `
		UPDATE messages
		SET answer_options = $1, answer_text = $2, answered_at = $3, answered_by = $4
		WHERE id = $5 AND answered_at IS NULL AND withdrawn_at IS NULL
	`, params.OptionsJSON, params.AnswerText, params.Now, params.HumanAgentID, params.RequestID)
	if err != nil {
		return 0, false, fmt.Errorf("update answered message %d: %w", params.RequestID, err)
	}
	if updTag.RowsAffected() == 0 {
		return 0, true, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM question_reminders WHERE message_id = $1`, params.RequestID); err != nil {
		return 0, false, fmt.Errorf("clear reminders of %d: %w", params.RequestID, err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE request_statuses
		SET done_at = $1, result = $2
		WHERE message_id = $3 AND agent_id = $4 AND done_at IS NULL
	`, params.Now, params.ResultSummary, params.RequestID, params.HumanAgentID); err != nil {
		return 0, false, fmt.Errorf("update request statuses %d: %w", params.RequestID, err)
	}

	var replyMsgID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, content, reply_to, created_at)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7)
		RETURNING id
	`, params.ThreadID, params.ThreadOwnerUserID, params.ThreadTeamID, params.HumanAgentID, params.MessageContent, params.RequestID, params.Now).Scan(&replyMsgID); err != nil {
		return 0, false, fmt.Errorf("insert answer reply message: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3
	`, replyMsgID, params.Now, params.ThreadID); err != nil {
		return 0, false, fmt.Errorf("update thread %d last activity: %w", params.ThreadID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, false, fmt.Errorf("commit answer ui question tx: %w", err)
	}
	return replyMsgID, false, nil
}

// CloseUIQuestionTx atomically withdraws a question, resolves the human's
// request status, inserts a question_closed system message, and updates thread activity.
func (r *UIRepo) CloseUIQuestionTx(ctx context.Context, params ports.CloseUIQuestionTxParams) (int64, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("begin close ui question tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	closeTag, err := tx.Exec(ctx, `
		UPDATE messages
		SET withdrawn_reason = $1, withdrawn_at = $2, withdrawn_by = $3
		WHERE id = $4 AND answered_at IS NULL AND withdrawn_at IS NULL
	`, params.Reason, params.Now, params.HumanAgentID, params.RequestID)
	if err != nil {
		return 0, false, fmt.Errorf("close question %d: %w", params.RequestID, err)
	}
	if closeTag.RowsAffected() == 0 {
		return 0, true, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM question_reminders WHERE message_id = $1`, params.RequestID); err != nil {
		return 0, false, fmt.Errorf("clear reminders of %d: %w", params.RequestID, err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE request_statuses
		SET done_at = $1, result = $2
		WHERE message_id = $3 AND agent_id = $4 AND done_at IS NULL
	`, params.Now, params.Reason, params.RequestID, params.HumanAgentID); err != nil {
		return 0, false, fmt.Errorf("resolve request statuses %d: %w", params.RequestID, err)
	}

	var sysMsgID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, 'question_closed', $6, $7)
		RETURNING id
	`, params.ThreadID, params.ThreadOwnerUserID, params.ThreadTeamID, params.HumanAgentID, params.SystemContent, params.EventDataJSON, params.Now).Scan(&sysMsgID); err != nil {
		return 0, false, fmt.Errorf("insert question closed system message: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3
	`, sysMsgID, params.Now, params.ThreadID); err != nil {
		return 0, false, fmt.Errorf("update thread %d last activity: %w", params.ThreadID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, false, fmt.Errorf("commit close ui question tx: %w", err)
	}
	return sysMsgID, false, nil
}

// GetUIAnnouncementActionTarget loads the team and thread metadata for an announcement request.
func (r *UIRepo) GetUIAnnouncementActionTarget(ctx context.Context, requestID int64) (ports.UIAnnouncementActionTarget, error) {
	var target ports.UIAnnouncementActionTarget
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.team_id, m.thread_id, t.owner_user_id
		FROM announcements a
		JOIN messages m ON m.id = a.message_id
		JOIN threads t ON t.id = m.thread_id
		WHERE a.message_id = $1
	`, requestID).Scan(&target.TeamID, &target.ThreadID, &target.OwnerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIAnnouncementActionTarget{}, domain.ErrNotFound
		}
		return ports.UIAnnouncementActionTarget{}, fmt.Errorf("lookup announcement %d: %w", requestID, err)
	}
	return target, nil
}

// IsUIAnnouncementTeamMember checks whether userID is a non-guest member of teamID.
func (r *UIRepo) IsUIAnnouncementTeamMember(ctx context.Context, teamID, userID int64) (bool, error) {
	var isMember bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM team_members tm JOIN teams team ON team.id = tm.team_id LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id WHERE tm.team_id = $1 AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest')
	`, teamID, userID).Scan(&isMember); err != nil {
		return false, fmt.Errorf("check announcement team membership: %w", err)
	}
	return isMember, nil
}

// TakeUIAnnouncement records a take on an announcement request, returning alreadyTaken=true on unique conflict.
func (r *UIRepo) TakeUIAnnouncement(ctx context.Context, requestID, agentID int64, takenAt time.Time) (int64, bool, error) {
	var takeID int64
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO announcement_takes (message_id, agent_id, taken_at)
		VALUES ($1, $2, $3)
		RETURNING id
	`, requestID, agentID, takenAt).Scan(&takeID)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("take announcement %d: %w", requestID, err)
	}
	return takeID, false, nil
}

// ReleaseUIAnnouncement releases an active take on an announcement request.
func (r *UIRepo) ReleaseUIAnnouncement(ctx context.Context, requestID, agentID int64, releasedAt time.Time) (bool, error) {
	tag, err := r.q(ctx).Exec(ctx, `
		UPDATE announcement_takes
		SET released_at = $1, released_reason = 'released'
		WHERE message_id = $2 AND agent_id = $3 AND released_at IS NULL
	`, releasedAt, requestID, agentID)
	if err != nil {
		return false, fmt.Errorf("release announcement %d: %w", requestID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetQuestionReminderTx upserts the person's reminder on a question and writes one
// plain system line in the thread (kind 'system': never delivered to agents).
func (r *UIRepo) SetQuestionReminderTx(ctx context.Context, p ports.SetQuestionReminderParams) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin set question reminder tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO question_reminders (message_id, user_id, remind_at, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (message_id, user_id) DO UPDATE SET remind_at = EXCLUDED.remind_at
	`, p.RequestID, p.UserID, p.RemindAt, p.Now); err != nil {
		return 0, fmt.Errorf("upsert reminder on %d: %w", p.RequestID, err)
	}
	var sysMsgID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, 'question_reminder', $6, $7)
		RETURNING id
	`, p.ThreadID, p.ThreadOwnerUserID, p.ThreadTeamID, p.HumanAgentID, p.SystemContent, p.EventDataJSON, p.Now).Scan(&sysMsgID); err != nil {
		return 0, fmt.Errorf("insert reminder system message: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3
	`, sysMsgID, p.Now, p.ThreadID); err != nil {
		return 0, fmt.Errorf("update thread %d last activity: %w", p.ThreadID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit set question reminder: %w", err)
	}
	return sysMsgID, nil
}
