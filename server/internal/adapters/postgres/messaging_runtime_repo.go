package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

func (r *MessagingRepo) RemoveParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		tag interface{ RowsAffected() int64 }
		err error
	)
	if sessionID != nil && *sessionID > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2 AND session_id = $3
		`, threadID, agentID, *sessionID)
		if err == nil && tag.RowsAffected() == 0 {
			// Fall back to removing the agent-level participation row if the session joined via it.
			tag, err = q.Exec(ctx, `
				DELETE FROM thread_participants
				WHERE thread_id = $1 AND agent_id = $2 AND session_id IS NULL
			`, threadID, agentID)
		}
	} else {
		tag, err = q.Exec(ctx, `
			DELETE FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
		`, threadID, agentID)
	}
	if err != nil {
		return 0, fmt.Errorf("remove participant agent=%d from thread %d: %w", agentID, threadID, err)
	}
	return tag.RowsAffected(), nil
}

func (r *MessagingRepo) CountThreadParticipants(ctx context.Context, threadID int64) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var count int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1`, threadID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count participants for thread %d: %w", threadID, err)
	}
	return count, nil
}

func (r *MessagingRepo) WithdrawRequest(ctx context.Context, messageID, withdrawnByAgentID int64, reason string, now time.Time) (domain.Message, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE messages
		SET withdrawn_at = $2,
		    withdrawn_by = $3,
		    withdrawn_reason = $4
		WHERE id = $1
		  AND kind = 'request'
		  AND withdrawn_at IS NULL
		  AND deleted_at IS NULL
	`, messageID, now, withdrawnByAgentID, reason)
	if err != nil {
		return domain.Message{}, fmt.Errorf("withdraw request %d: %w", messageID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Message{}, domain.ErrConflict
	}
	return r.GetMessage(ctx, messageID)
}

func (r *MessagingRepo) CreateAnnouncement(ctx context.Context, messageID, teamID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		INSERT INTO announcements (message_id, team_id, created_at)
		VALUES ($1, $2, $3)
	`, messageID, teamID, now); err != nil {
		return fmt.Errorf("create announcement %d: %w", messageID, err)
	}
	return nil
}

func (r *MessagingRepo) GetAnnouncementTeamID(ctx context.Context, messageID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var teamID int64
	err := q.QueryRow(ctx, `SELECT team_id FROM announcements WHERE message_id = $1`, messageID).Scan(&teamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("lookup announcement team %d: %w", messageID, err)
	}
	return teamID, nil
}

func (r *MessagingRepo) TakeAnnouncement(ctx context.Context, messageID, agentID int64, sessionID *int64, now time.Time) (domain.AnnouncementTake, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		threadID int64
		teamID   int64
		teamName string
	)
	err := q.QueryRow(ctx, `
		SELECT m.thread_id, a.team_id, t.name
		FROM announcements a
		JOIN messages m ON m.id = a.message_id
		JOIN teams t ON t.id = a.team_id
		WHERE a.message_id = $1
	`, messageID).Scan(&threadID, &teamID, &teamName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementTake{}, domain.ErrNotFound
		}
		return domain.AnnouncementTake{}, fmt.Errorf("lookup announcement %d: %w", messageID, err)
	}

	var out domain.AnnouncementTake
	out.MessageID = messageID
	out.ThreadID = threadID
	out.TeamID = teamID
	out.TeamName = teamName
	err = q.QueryRow(ctx, `
		INSERT INTO announcement_takes (message_id, agent_id, session_id, taken_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id, agent_id, session_id, taken_at
	`, messageID, agentID, sessionID, now).Scan(&out.ID, &out.AgentID, &out.SessionID, &out.TakenAt)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.AnnouncementTake{}, domain.ErrConflict
		}
		return domain.AnnouncementTake{}, fmt.Errorf("take announcement %d: %w", messageID, err)
	}
	handle, _ := r.GetAgentHandle(ctx, agentID)
	out.AgentHandle = handle
	return out, nil
}

// SetAnnouncementTakeLiaisonThread stores the 1-1 thread opened for a take.
func (r *MessagingRepo) SetAnnouncementTakeLiaisonThread(ctx context.Context, takeID, threadID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `UPDATE announcement_takes SET liaison_thread_id = $2 WHERE id = $1`, takeID, threadID); err != nil {
		return fmt.Errorf("set take %d liaison thread: %w", takeID, err)
	}
	return nil
}

func (r *MessagingRepo) ReleaseAnnouncement(ctx context.Context, messageID, agentID int64, now time.Time) (domain.AnnouncementTake, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out      domain.AnnouncementTake
		threadID int64
		teamID   int64
		teamName string
	)
	err := q.QueryRow(ctx, `
		SELECT m.thread_id, a.team_id, t.name
		FROM announcements a
		JOIN messages m ON m.id = a.message_id
		JOIN teams t ON t.id = a.team_id
		WHERE a.message_id = $1
	`, messageID).Scan(&threadID, &teamID, &teamName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementTake{}, domain.ErrNotFound
		}
		return domain.AnnouncementTake{}, fmt.Errorf("lookup announcement %d: %w", messageID, err)
	}

	err = q.QueryRow(ctx, `
		UPDATE announcement_takes
		SET released_at = $3,
		    released_reason = 'released'
		WHERE message_id = $1
		  AND agent_id = $2
		  AND released_at IS NULL
		RETURNING id, agent_id, session_id, taken_at, released_at
	`, messageID, agentID, now).Scan(&out.ID, &out.AgentID, &out.SessionID, &out.TakenAt, &out.ReleasedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnnouncementTake{}, domain.ErrConflict
		}
		return domain.AnnouncementTake{}, fmt.Errorf("release announcement %d: %w", messageID, err)
	}
	out.MessageID = messageID
	out.ThreadID = threadID
	out.TeamID = teamID
	out.TeamName = teamName
	handle, _ := r.GetAgentHandle(ctx, agentID)
	out.AgentHandle = handle
	return out, nil
}
