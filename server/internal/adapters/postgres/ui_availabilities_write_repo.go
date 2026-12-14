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

var _ ports.UIAvailabilitiesWriteRepository = (*UIRepo)(nil)

func formatAvailabilityExpiryPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// ResolveOwnedAgentByID resolves a non-human agent owned by userID by its numeric ID.
func (r *UIRepo) ResolveOwnedAgentByID(ctx context.Context, userID, agentID int64) (ports.UIOwnedAgentRow, error) {
	var out ports.UIOwnedAgentRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1 AND a.agent_type <> 'human' AND m.owner_user_id = $2
	`, agentID, userID).Scan(&out.ID, &out.Name, &out.MachineName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIOwnedAgentRow{}, domain.ErrNotFound
		}
		return ports.UIOwnedAgentRow{}, fmt.Errorf("resolve agent %d: %w", agentID, err)
	}
	return out, nil
}

// ResolveOwnedAgentByHandle resolves a non-human agent owned by userID by agent name and machine name.
func (r *UIRepo) ResolveOwnedAgentByHandle(ctx context.Context, userID int64, agentName, machineName string) (ports.UIOwnedAgentRow, error) {
	var out ports.UIOwnedAgentRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.name = $1 AND m.name = $2 AND a.agent_type <> 'human' AND m.owner_user_id = $3
	`, agentName, machineName, userID).Scan(&out.ID, &out.Name, &out.MachineName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIOwnedAgentRow{}, domain.ErrNotFound
		}
		return ports.UIOwnedAgentRow{}, fmt.Errorf("resolve agent %s@%s: %w", agentName, machineName, err)
	}
	return out, nil
}

// ListOpenSessionsForAgent returns all non-ended sessions belonging to an agent ordered newest-first.
func (r *UIRepo) ListOpenSessionsForAgent(ctx context.Context, agentID int64) ([]ports.UIOpenAgentSessionRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT id, code, COALESCE(role, '')
		FROM sessions
		WHERE agent_id = $1 AND ended_at IS NULL
		ORDER BY id DESC
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list open sessions: %w", err)
	}
	defer rows.Close()

	out := make([]ports.UIOpenAgentSessionRow, 0)
	for rows.Next() {
		var row ports.UIOpenAgentSessionRow
		if err := rows.Scan(&row.ID, &row.Code, &row.Role); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open sessions: %w", err)
	}
	return out, nil
}

// IsLiaisonSessionConflicting reports whether sessionID is already assigned to another active availability.
func (r *UIRepo) IsLiaisonSessionConflicting(ctx context.Context, sessionID, exceptAvailabilityID int64) (bool, error) {
	var conflict bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM availabilities
			WHERE liaison_session_id = $1 AND revoked_at IS NULL AND id <> $2
		)
	`, sessionID, exceptAvailabilityID).Scan(&conflict)
	if err != nil {
		return false, fmt.Errorf("check liaison conflict: %w", err)
	}
	return conflict, nil
}

// HasActiveAvailability reports whether an agent already has a non-revoked availability for a team.
func (r *UIRepo) HasActiveAvailability(ctx context.Context, agentID, teamID int64) (bool, error) {
	var exists bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM availabilities
			WHERE agent_id = $1 AND team_id = $2 AND revoked_at IS NULL
		)
	`, agentID, teamID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check existing availability: %w", err)
	}
	return exists, nil
}

// GetAvailabilityForMutation loads an active availability authorized for mutation by userID.
func (r *UIRepo) GetAvailabilityForMutation(ctx context.Context, userID, availabilityID int64) (ports.UIAvailabilityMutationRow, error) {
	var out ports.UIAvailabilityMutationRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT av.agent_id, av.team_id, av.direction, av.expires_at, av.liaison_session_id
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE av.id = $1 AND av.revoked_at IS NULL AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, availabilityID, userID).Scan(&out.AgentID, &out.TeamID, &out.Direction, &out.ExpiresAt, &out.LiaisonSessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIAvailabilityMutationRow{}, domain.ErrNotFound
		}
		return ports.UIAvailabilityMutationRow{}, fmt.Errorf("load availability %d: %w", availabilityID, err)
	}
	return out, nil
}

// GetLiaisonLaunchContext loads agent, machine, team, organization, and owner display details for liaison spawn.
func (r *UIRepo) GetLiaisonLaunchContext(ctx context.Context, userID, agentID, teamID int64) (ports.UILiaisonLaunchContextRow, error) {
	var out ports.UILiaisonLaunchContextRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.name, a.agent_type, COALESCE(a.repo, ''), m.name, m.retired_at
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1 AND m.owner_user_id = $2
	`, agentID, userID).Scan(&out.AgentName, &out.AgentType, &out.AgentRepo, &out.MachineName, &out.MachineRetiredAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UILiaisonLaunchContextRow{}, domain.ErrNotFound
		}
		return ports.UILiaisonLaunchContextRow{}, fmt.Errorf("load agent %d for liaison launch: %w", agentID, err)
	}
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT tm.name, COALESCE(o.name, '')
		FROM teams tm
		LEFT JOIN organizations o ON o.id = tm.organization_id
		WHERE tm.id = $1
	`, teamID).Scan(&out.TeamName, &out.OrgName); err != nil {
		return ports.UILiaisonLaunchContextRow{}, fmt.Errorf("load team %d for liaison launch: %w", teamID, err)
	}
	_ = r.q(ctx).QueryRow(ctx, `SELECT COALESCE(display_name, name) FROM users WHERE id = $1`, userID).Scan(&out.OwnerDisplayName)
	return out, nil
}

// CreateAvailabilityTx inserts a new availability and records an availability.grant audit entry.
func (r *UIRepo) CreateAvailabilityTx(ctx context.Context, p ports.CreateAvailabilityTxParams) (int64, error) {
	var avID int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		err := r.q(txCtx).QueryRow(txCtx, `
			INSERT INTO availabilities (agent_id, team_id, direction, expires_at, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id
		`, p.AgentID, p.TeamID, p.Direction, p.ExpiresAt, p.ActorUserID, p.Now, p.LiaisonSessionID).Scan(&avID)
		if err != nil {
			return fmt.Errorf("insert availability: %w", err)
		}
		uid := p.ActorUserID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "availability.grant", "availability", &avID, map[string]any{
			"agent":      p.AgentHandle,
			"team":       p.TeamName,
			"direction":  p.Direction,
			"expires_at": formatAvailabilityExpiryPtr(p.ExpiresAt),
			"liaison":    p.LiaisonMode,
		}); err != nil {
			return fmt.Errorf("audit availability.grant: %w", err)
		}
		return nil
	})
	return avID, err
}

// UpdateAvailabilityTx updates an active availability and records an availability.update audit entry.
func (r *UIRepo) UpdateAvailabilityTx(ctx context.Context, p ports.UpdateAvailabilityTxParams) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		if _, err := r.q(txCtx).Exec(txCtx, `
			UPDATE availabilities
			SET direction = $1, expires_at = $2, updated_at = $3, liaison_session_id = $4
			WHERE id = $5 AND revoked_at IS NULL
		`, p.Direction, p.ExpiresAt, p.Now, p.LiaisonSessionID, p.AvailabilityID); err != nil {
			return fmt.Errorf("update availability %d: %w", p.AvailabilityID, err)
		}
		uid := p.ActorUserID
		avID := p.AvailabilityID
		details := map[string]any{
			"direction":  p.Direction,
			"expires_at": formatAvailabilityExpiryPtr(p.ExpiresAt),
		}
		if p.LiaisonMode != "" {
			details["liaison"] = p.LiaisonMode
		}
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "availability.update", "availability", &avID, details); err != nil {
			return fmt.Errorf("audit availability.update: %w", err)
		}
		return nil
	})
}

// RevokeAvailabilityTx revokes an availability, releases takes, removes team thread participations, announces withdrawals, and audits.
func (r *UIRepo) RevokeAvailabilityTx(ctx context.Context, p ports.RevokeAvailabilityTxParams) ([]int64, error) {
	var threadsLeft []int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		tag, err := q.Exec(txCtx, `
			UPDATE availabilities
			SET revoked_at = $1, revoked_by = $2
			WHERE id = $3 AND revoked_at IS NULL
		`, p.Now, p.ActorUserID, p.AvailabilityID)
		if err != nil {
			return fmt.Errorf("revoke availability %d: %w", p.AvailabilityID, err)
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		if _, err := q.Exec(txCtx, `
			UPDATE announcement_takes
			SET released_at = $1, released_reason = 'revoked'
			WHERE agent_id = $2
			  AND released_at IS NULL
			  AND message_id IN (SELECT message_id FROM announcements WHERE team_id = $3)
		`, p.Now, p.AgentID, p.TeamID); err != nil {
			return fmt.Errorf("release announcement takes: %w", err)
		}
		leftRows, err := q.Query(txCtx, `
			DELETE FROM thread_participants tp
			USING threads t
			WHERE tp.thread_id = t.id AND t.team_id = $1 AND tp.agent_id = $2
			RETURNING tp.thread_id, tp.agent_id
		`, p.TeamID, p.AgentID)
		if err != nil {
			return fmt.Errorf("remove team thread participations: %w", err)
		}
		defer leftRows.Close()
		pairs, ids, err := collectWithdrawnParticipations(leftRows)
		if err != nil {
			return err
		}
		if err := r.announceWithdrawalsTx(txCtx, p.Now, p.ActorUserID, pairs); err != nil {
			return err
		}
		uid := p.ActorUserID
		avID := p.AvailabilityID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "availability.revoke", "availability", &avID, map[string]any{
			"agent_id": p.AgentID,
			"team_id":  p.TeamID,
		}); err != nil {
			return fmt.Errorf("audit availability.revoke: %w", err)
		}
		threadsLeft = ids
		return nil
	})
	return threadsLeft, err
}

// GetOpenSessionCode returns the session code and true when sessionID exists and is still open.
func (r *UIRepo) GetOpenSessionCode(ctx context.Context, sessionID int64) (string, bool, error) {
	var code string
	var endedAt *time.Time
	err := r.q(ctx).QueryRow(ctx, `
		SELECT code, ended_at FROM sessions WHERE id = $1
	`, sessionID).Scan(&code, &endedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("load session %d: %w", sessionID, err)
	}
	if endedAt != nil {
		return "", false, nil
	}
	return code, true, nil
}

// SetMachineLaunchesElsewhereTx updates a machine's launches_elsewhere flag and records an audit entry.
func (r *UIRepo) SetMachineLaunchesElsewhereTx(ctx context.Context, actorUserID, machineID int64, allow bool, now time.Time) (bool, error) {
	var updated bool
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		tag, err := r.q(txCtx).Exec(txCtx, `
			UPDATE machines SET launches_elsewhere = $1
			WHERE id = $2 AND kind = 'machine' AND NOT is_operator AND NOT is_interface AND retired_at IS NULL
		`, allow, machineID)
		if err != nil {
			return fmt.Errorf("set launch scope of machine %d: %w", machineID, err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		uid := actorUserID
		mID := machineID
		if err := r.insertInvitationAuditLog(txCtx, now, &uid, "machine.launches_elsewhere", "machine", &mID, map[string]any{
			"launches_elsewhere": allow,
		}); err != nil {
			return fmt.Errorf("audit launch scope of machine %d: %w", machineID, err)
		}
		updated = true
		return nil
	})
	return updated, err
}
