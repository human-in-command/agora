package postgres

// MessagingRepo participants: thread membership, pending and offline invitations
// and live session checks.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *MessagingRepo) AddParticipant(ctx context.Context, p domain.ThreadParticipant) (domain.ThreadParticipant, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out    domain.ThreadParticipant
		joined time.Time
	)
	err := q.QueryRow(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
		RETURNING id, thread_id, agent_id, session_id, role, joined_at, added_by, reads_from
	`, p.ThreadID, p.AgentID, p.SessionID, p.Role, p.JoinedAt, p.AddedBy, p.ReadsFrom).Scan(
		&out.ID, &out.ThreadID, &out.AgentID, &out.SessionID, &out.Role, &joined, &out.AddedBy, &out.ReadsFrom,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			existing, found, findErr := r.FindParticipant(ctx, p.ThreadID, p.AgentID, p.SessionID)
			if findErr != nil {
				return domain.ThreadParticipant{}, false, findErr
			}
			if found {
				return existing, false, nil
			}
			return p, false, nil
		}
		return domain.ThreadParticipant{}, false, fmt.Errorf("add participant to thread %d: %w", p.ThreadID, err)
	}
	out.JoinedAt = joined
	return out, true, nil
}

func (r *MessagingRepo) GetThreadMaxMessageID(ctx context.Context, threadID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var maxID int64
	if err := q.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM messages WHERE thread_id = $1`, threadID).Scan(&maxID); err != nil {
		return 0, fmt.Errorf("get max message id for thread %d: %w", threadID, err)
	}
	return maxID, nil
}

func (r *MessagingRepo) ListParticipants(ctx context.Context, threadID int64) ([]domain.ThreadParticipant, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tp.id, tp.thread_id, tp.agent_id, tp.session_id, tp.role, tp.joined_at, tp.added_by, tp.reads_from,
		       a.name, a.agent_type, m.id, m.name, COALESCE(a.user_id, m.owner_user_id),
		       COALESCE(s.code, ''), COALESCE(s.role, '')
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = $1
		  AND (tp.session_id IS NULL OR s.ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch')))
		ORDER BY tp.joined_at ASC, tp.id ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list participants for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.ThreadParticipant, 0)
	for rows.Next() {
		var p domain.ThreadParticipant
		if err := rows.Scan(
			&p.ID, &p.ThreadID, &p.AgentID, &p.SessionID, &p.Role, &p.JoinedAt, &p.AddedBy, &p.ReadsFrom,
			&p.AgentName, &p.AgentType, &p.MachineID, &p.MachineName, &p.OwnerUserID, &p.SessionCode, &p.SessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan participant: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate participants: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) ListParticipantsByThreads(ctx context.Context, threadIDs []int64) (map[int64][]domain.ThreadParticipant, error) {
	out := make(map[int64][]domain.ThreadParticipant)
	if len(threadIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tp.id, tp.thread_id, tp.agent_id, tp.session_id, tp.role, tp.joined_at, tp.added_by, tp.reads_from,
		       a.name, a.agent_type, m.id, m.name, COALESCE(a.user_id, m.owner_user_id),
		       COALESCE(s.code, ''), COALESCE(s.role, '')
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = ANY($1::bigint[])
		  AND (tp.session_id IS NULL OR s.ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch')))
		ORDER BY tp.thread_id ASC, tp.joined_at ASC, tp.id ASC
	`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list participants by threads: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var p domain.ThreadParticipant
		if err := rows.Scan(
			&p.ID, &p.ThreadID, &p.AgentID, &p.SessionID, &p.Role, &p.JoinedAt, &p.AddedBy, &p.ReadsFrom,
			&p.AgentName, &p.AgentType, &p.MachineID, &p.MachineName, &p.OwnerUserID, &p.SessionCode, &p.SessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan participant: %w", err)
		}
		out[p.ThreadID] = append(out[p.ThreadID], p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate participants: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) FindParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64) (domain.ThreadParticipant, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var p domain.ThreadParticipant
	err := q.QueryRow(ctx, `
		SELECT tp.id, tp.thread_id, tp.agent_id, tp.session_id, tp.role, tp.joined_at, tp.added_by, tp.reads_from,
		       a.name, a.agent_type, m.id, m.name, COALESCE(a.user_id, m.owner_user_id),
		       COALESCE(s.code, ''), COALESCE(s.role, '')
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = $1
		  AND tp.agent_id = $2
		  AND (tp.session_id IS NULL OR ($3::bigint IS NOT NULL AND tp.session_id = $3))
		ORDER BY (tp.session_id IS NOT NULL) DESC, tp.id ASC
		LIMIT 1
	`, threadID, agentID, sessionID).Scan(
		&p.ID, &p.ThreadID, &p.AgentID, &p.SessionID, &p.Role, &p.JoinedAt, &p.AddedBy, &p.ReadsFrom,
		&p.AgentName, &p.AgentType, &p.MachineID, &p.MachineName, &p.OwnerUserID, &p.SessionCode, &p.SessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadParticipant{}, false, nil
		}
		return domain.ThreadParticipant{}, false, fmt.Errorf("find participant (%d, %d): %w", threadID, agentID, err)
	}
	return p, true, nil
}

const pendingInviteSelect = `
	SELECT p.id, p.thread_id, p.team_id, p.target_agent_id, p.target_session_id,
	       p.owner_user_id, p.requester_agent_id, p.requester_session_id,
	       p.requester_handle, p.reason, p.state, p.created_at, p.decided_at, p.decided_by,
	       th.subject, tm.name, a.name, m.name, m.id,
	       COALESCE(NULLIF(u.display_name, ''), u.login)
	FROM pending_agent_invites p
	JOIN threads th ON th.id = p.thread_id
	JOIN teams tm ON tm.id = p.team_id
	JOIN agents a ON a.id = p.target_agent_id
	JOIN machines m ON m.id = a.machine_id
	JOIN users u ON u.id = p.owner_user_id
`

func scanPendingAgentInvite(row pgx.Row) (domain.PendingAgentInvite, error) {
	var inv domain.PendingAgentInvite
	err := row.Scan(
		&inv.ID, &inv.ThreadID, &inv.TeamID, &inv.TargetAgentID, &inv.TargetSessionID,
		&inv.OwnerUserID, &inv.RequesterAgentID, &inv.RequesterSessionID,
		&inv.RequesterHandle, &inv.Reason, &inv.State, &inv.CreatedAt, &inv.DecidedAt, &inv.DecidedBy,
		&inv.ThreadSubject, &inv.TeamName, &inv.TargetAgentName, &inv.TargetMachineName, &inv.TargetMachineID,
		&inv.OwnerName,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.PendingAgentInvite{}, domain.ErrNotFound
		}
		return domain.PendingAgentInvite{}, err
	}
	return inv, nil
}

func (r *MessagingRepo) CreateOrReusePendingAgentInvite(ctx context.Context, inv domain.PendingAgentInvite) (domain.PendingAgentInvite, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var insertedID int64
	err := q.QueryRow(ctx, `
		INSERT INTO pending_agent_invites (
			thread_id, team_id, target_agent_id, target_session_id,
			owner_user_id, requester_agent_id, requester_session_id,
			requester_handle, reason, state, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending', $10)
		ON CONFLICT (thread_id, target_agent_id) WHERE state = 'pending' DO NOTHING
		RETURNING id
	`,
		inv.ThreadID, inv.TeamID, inv.TargetAgentID, inv.TargetSessionID,
		inv.OwnerUserID, inv.RequesterAgentID, inv.RequesterSessionID,
		inv.RequesterHandle, inv.Reason, inv.CreatedAt,
	).Scan(&insertedID)
	created := true
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.PendingAgentInvite{}, false, fmt.Errorf("create pending agent invite: %w", err)
		}
		created = false
		if err := q.QueryRow(ctx, `
			SELECT id
			FROM pending_agent_invites
			WHERE thread_id = $1 AND target_agent_id = $2 AND state = 'pending'
			LIMIT 1
		`, inv.ThreadID, inv.TargetAgentID).Scan(&insertedID); err != nil {
			return domain.PendingAgentInvite{}, false, fmt.Errorf("load existing pending agent invite: %w", err)
		}
	}
	loaded, err := r.GetPendingAgentInvite(ctx, insertedID)
	if err != nil {
		return domain.PendingAgentInvite{}, false, err
	}
	return loaded, created, nil
}

func (r *MessagingRepo) GetPendingAgentInvite(ctx context.Context, inviteID int64) (domain.PendingAgentInvite, error) {
	q := QuerierFromContext(ctx, r.pool)
	inv, err := scanPendingAgentInvite(q.QueryRow(ctx, pendingInviteSelect+` WHERE p.id = $1`, inviteID))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PendingAgentInvite{}, domain.ErrNotFound
		}
		return domain.PendingAgentInvite{}, fmt.Errorf("get pending agent invite %d: %w", inviteID, err)
	}
	return inv, nil
}

func (r *MessagingRepo) DecidePendingAgentInvite(ctx context.Context, inviteID int64, newState string, decidedBy int64, at time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE pending_agent_invites
		SET state = $2, decided_at = $3, decided_by = $4
		WHERE id = $1 AND state = 'pending'
	`, inviteID, newState, at, decidedBy)
	if err != nil {
		return false, fmt.Errorf("decide pending agent invite %d: %w", inviteID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *MessagingRepo) CancelPendingAgentInvitesForThread(ctx context.Context, threadID int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE pending_agent_invites
		SET state = 'cancelled', decided_at = $2
		WHERE thread_id = $1 AND state = 'pending'
	`, threadID, at)
	if err != nil {
		return fmt.Errorf("cancel pending agent invites for thread %d: %w", threadID, err)
	}
	return nil
}

// CreateOfflineInvitation records a pending invitation for an agent without a
// live session. It is idempotent per (thread, agent) while one is still pending.
func (r *MessagingRepo) CreateOfflineInvitation(ctx context.Context, in ports.OfflineInvitationInput) (int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO pending_invitations (
			thread_id, agent_id, invited_by, invited_by_kind, invited_by_label,
			include_history, reads_from, created_at, expires_at, state
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending')
		ON CONFLICT (thread_id, agent_id) WHERE state = 'pending' DO NOTHING
		RETURNING id
	`, in.ThreadID, in.AgentID, in.InvitedBy, in.InvitedByKind, in.InvitedByLabel,
		in.IncludeHistory, in.ReadsFrom, in.CreatedAt, in.ExpiresAt).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, fmt.Errorf("create offline invitation: %w", err)
	}
	if err := q.QueryRow(ctx, `
		SELECT id FROM pending_invitations
		WHERE thread_id = $1 AND agent_id = $2 AND state = 'pending' LIMIT 1
	`, in.ThreadID, in.AgentID).Scan(&id); err != nil {
		return 0, false, fmt.Errorf("load existing offline invitation: %w", err)
	}
	return id, false, nil
}

// SetOfflineInvitationMessage links the invitation to its system line.
func (r *MessagingRepo) SetOfflineInvitationMessage(ctx context.Context, id, messageID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `UPDATE pending_invitations SET message_id = $2 WHERE id = $1`, id, messageID); err != nil {
		return fmt.Errorf("link offline invitation %d to message: %w", id, err)
	}
	return nil
}

// ListTeamListeningLiaisonMachineIDs returns the distinct machine IDs hosting
// active listening liaison sessions for the given team so team announcements
// can push immediate EventBus wakeups even to off-thread liaisons.
func (r *MessagingRepo) ListTeamListeningLiaisonMachineIDs(ctx context.Context, teamID int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT m.id
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN sessions s ON s.id = av.liaison_session_id
		JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		WHERE av.team_id = $1
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > now())
		  AND av.direction IN ('listen', 'both')
		  AND s.ended_at IS NULL
		  AND COALESCE(mb.role, 'member') <> 'guest'
		ORDER BY m.id ASC
	`, teamID)
	if err != nil {
		return nil, fmt.Errorf("list listening liaison machines for team %d: %w", teamID, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan liaison machine id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate liaison machine ids: %w", err)
	}
	return ids, nil
}

// AgentHasLiveSession reports whether the agent has at least one open session.
func (r *MessagingRepo) AgentHasLiveSession(ctx context.Context, agentID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ok bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE agent_id = $1 AND (ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = sessions.id AND h.state IN ('hibernated', 'launch'))))`, agentID).Scan(&ok); err != nil {
		return false, fmt.Errorf("check live session of agent %d: %w", agentID, err)
	}
	return ok, nil
}
