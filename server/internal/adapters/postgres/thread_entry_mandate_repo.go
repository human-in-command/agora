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

var _ ports.ThreadEntryMandateRepository = (*MessagingRepo)(nil)

// GetThreadEntryMeta returns thread metadata needed to evaluate a join request.
func (r *MessagingRepo) GetThreadEntryMeta(ctx context.Context, threadID int64) (ports.ThreadEntryMeta, error) {
	q := QuerierFromContext(ctx, r.pool)
	var meta ports.ThreadEntryMeta
	err := q.QueryRow(ctx, `
		SELECT state, access, scope, owner_user_id, team_id, created_by, created_session
		FROM threads
		WHERE id = $1
	`, threadID).Scan(
		&meta.State,
		&meta.Access,
		&meta.Scope,
		&meta.OwnerUserID,
		&meta.TeamID,
		&meta.CreatedBy,
		&meta.CreatedSessionID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.ThreadEntryMeta{}, domain.ErrNotFound
		}
		return ports.ThreadEntryMeta{}, fmt.Errorf("load thread %d for join request: %w", threadID, err)
	}
	return meta, nil
}

// IsNonGuestTeamMember reports whether userID belongs to teamID with a non-guest role.
func (r *MessagingRepo) IsNonGuestTeamMember(ctx context.Context, teamID, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var isMember bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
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
		return false, fmt.Errorf("check non-guest team %d member %d: %w", teamID, userID, err)
	}
	return isMember, nil
}

// IsSessionThreadParticipant reports whether agentID/sessionID is already a participant in threadID.
func (r *MessagingRepo) IsSessionThreadParticipant(ctx context.Context, threadID, agentID, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var already bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
			  AND (session_id IS NULL OR session_id = $3)
		)
	`, threadID, agentID, sessionID).Scan(&already)
	if err != nil {
		return false, fmt.Errorf("check participant in thread %d: %w", threadID, err)
	}
	return already, nil
}

// CountRecentEntryRequests counts entry requests submitted by sessionID for threadID since the given time.
func (r *MessagingRepo) CountRecentEntryRequests(ctx context.Context, threadID, sessionID int64, since time.Time) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var recentCount int
	err := q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM entry_requests
		WHERE thread_id = $1 AND session_id = $2 AND created_at > $3
	`, threadID, sessionID, since).Scan(&recentCount)
	if err != nil {
		return 0, fmt.Errorf("count recent entry requests for thread %d: %w", threadID, err)
	}
	return recentCount, nil
}

// CreateEntryRequest inserts a new entry request and returns its generated ID.
func (r *MessagingRepo) CreateEntryRequest(ctx context.Context, threadID, agentID, sessionID int64, reason string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reqID int64
	err := q.QueryRow(ctx, `
		INSERT INTO entry_requests (thread_id, agent_id, session_id, reason, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, threadID, agentID, sessionID, reason, now).Scan(&reqID)
	if err != nil {
		return 0, fmt.Errorf("insert entry_request: %w", err)
	}
	return reqID, nil
}

// GetAgentIdentityByID returns the agent name, machine name, and agent type for agentID.
func (r *MessagingRepo) GetAgentIdentityByID(ctx context.Context, agentID int64) (ports.ThreadCreatorInfo, error) {
	q := QuerierFromContext(ctx, r.pool)
	var info ports.ThreadCreatorInfo
	err := q.QueryRow(ctx, `
		SELECT a.name, m.name, a.agent_type
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, agentID).Scan(&info.AgentName, &info.MachineName, &info.AgentType)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.ThreadCreatorInfo{}, domain.ErrNotFound
		}
		return ports.ThreadCreatorInfo{}, fmt.Errorf("get agent %d identity: %w", agentID, err)
	}
	return info, nil
}

// IsSessionOpen reports whether sessionID exists and has not ended.
func (r *MessagingRepo) IsSessionOpen(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ended *time.Time
	err := q.QueryRow(ctx, `SELECT ended_at FROM sessions WHERE id = $1`, sessionID).Scan(&ended)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check session %d open: %w", sessionID, err)
	}
	return ended == nil, nil
}

// InsertSignalBreadcrumb inserts a 'signal' breadcrumb targeting toAgent (and optionally toSession).
func (r *MessagingRepo) InsertSignalBreadcrumb(ctx context.Context, toAgent, threadID int64, line string, fromAgent *int64, now time.Time, toSession *int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, from_agent, created_at, to_session)
		VALUES ($1, $2, 'signal', $3, $4, $5, $6)
	`, toAgent, threadID, line, fromAgent, now, toSession); err != nil {
		return fmt.Errorf("insert signal breadcrumb for thread %d: %w", threadID, err)
	}
	return nil
}

// ListPendingEntryRequests lists pending entry requests for threadID in FIFO order.
func (r *MessagingRepo) ListPendingEntryRequests(ctx context.Context, threadID int64) ([]ports.PendingEntryRequestRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT er.id, er.agent_id, er.session_id, a.name, m.name, s.code, COALESCE(s.role, '')
		FROM entry_requests er
		JOIN agents a ON a.id = er.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN sessions s ON s.id = er.session_id
		WHERE er.thread_id = $1
		ORDER BY er.created_at ASC, er.id ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list entry requests for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var pending []ports.PendingEntryRequestRow
	for rows.Next() {
		var pr ports.PendingEntryRequestRow
		if err := rows.Scan(&pr.ID, &pr.AgentID, &pr.SessionID, &pr.AgentName, &pr.MachineName, &pr.SessionCode, &pr.SessionRole); err != nil {
			return nil, fmt.Errorf("scan entry request for thread %d: %w", threadID, err)
		}
		pending = append(pending, pr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entry requests for thread %d: %w", threadID, err)
	}
	return pending, nil
}

// DeleteEntryRequest deletes a pending entry request by ID.
func (r *MessagingRepo) DeleteEntryRequest(ctx context.Context, requestID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `DELETE FROM entry_requests WHERE id = $1`, requestID); err != nil {
		return fmt.Errorf("delete entry_request %d: %w", requestID, err)
	}
	return nil
}

// TakeThreadMandateTx locks the thread, verifies eligibility via checkAllowed,
// transfers the mandate, and records the system message and decision atomically.
func (r *MessagingRepo) TakeThreadMandateTx(
	ctx context.Context,
	p ports.TakeThreadMandateTxParams,
	checkAllowed func(ports.ThreadMandateLockRow) error,
) (int64, error) {
	var sysMsgID int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := QuerierFromContext(txCtx, r.pool)
		var row ports.ThreadMandateLockRow
		err := q.QueryRow(txCtx, `
			SELECT state, owner_user_id, team_id, mandate_mode, mandate_holder, mandate_session
			FROM threads
			WHERE id = $1
			FOR UPDATE
		`, p.ThreadID).Scan(&row.State, &row.OwnerUserID, &row.TeamID, &row.MandateMode, &row.PrevHolder, &row.PrevSession)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("lock thread %d for mandate: %w", p.ThreadID, err)
		}

		if err := q.QueryRow(txCtx, `
			SELECT EXISTS(
				SELECT 1
				FROM thread_participants
				WHERE thread_id = $1 AND agent_id = $2
				  AND (session_id IS NULL OR session_id = $3)
			)
		`, p.ThreadID, p.ActorAgentID, p.ActorSessionID).Scan(&row.IsParticipant); err != nil {
			return fmt.Errorf("check participant for mandate on thread %d: %w", p.ThreadID, err)
		}

		if err := checkAllowed(row); err != nil {
			return err
		}

		sysMsgID, err = applyThreadMandateWrites(txCtx, q, p, row)
		return err
	})
	if err != nil {
		return 0, err
	}
	return sysMsgID, nil
}

func applyThreadMandateWrites(
	ctx context.Context,
	q Querier,
	p ports.TakeThreadMandateTxParams,
	row ports.ThreadMandateLockRow,
) (int64, error) {
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_holder = $1,
		    mandate_session = $2,
		    mandate_since = $3,
		    last_activity_at = $3
		WHERE id = $4
	`, p.ActorAgentID, p.ActorSessionID, p.Now, p.ThreadID); err != nil {
		return 0, fmt.Errorf("update thread %d mandate: %w", p.ThreadID, err)
	}

	if _, err := q.Exec(ctx, `
		INSERT INTO mandate_transfers (thread_id, from_agent, to_agent, human_spoke_at, line, session_id, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, p.ThreadID, row.PrevHolder, p.ActorAgentID, p.SpokeAt, p.Line, p.ActorSessionID, p.Now); err != nil {
		return 0, fmt.Errorf("insert mandate transfer for thread %d: %w", p.ThreadID, err)
	}

	var sysMsgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, 'mandate', $7, $8)
		RETURNING id
	`, p.ThreadID, row.OwnerUserID, row.TeamID, p.ActorAgentID, p.ActorSessionID, p.SysText, p.EventDataJSON, p.Now).Scan(&sysMsgID); err != nil {
		return 0, fmt.Errorf("insert mandate system message for thread %d: %w", p.ThreadID, err)
	}

	if _, err := q.Exec(ctx, `
		UPDATE threads SET last_message_id = $2, last_activity_at = $3 WHERE id = $1
	`, p.ThreadID, sysMsgID, p.Now); err != nil {
		return 0, fmt.Errorf("update thread %d last_message_id: %w", p.ThreadID, err)
	}

	if _, err := q.Exec(ctx, `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, session_id, message_id, created_at)
		VALUES ($1, 'mandate', $2, FALSE, $3, $4, $5, $6)
	`, p.ThreadID, p.DecisionText, p.ActorAgentID, p.ActorSessionID, sysMsgID, p.Now); err != nil {
		return 0, fmt.Errorf("insert mandate decision for thread %d: %w", p.ThreadID, err)
	}

	return sysMsgID, nil
}
