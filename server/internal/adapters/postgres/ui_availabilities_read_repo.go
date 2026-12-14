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

var _ ports.UIAvailabilitiesReadRepository = (*UIRepo)(nil)

func scanUIAvailabilityRow(scanner interface{ Scan(...any) error }) (ports.UIAvailabilityRow, error) {
	var row ports.UIAvailabilityRow
	err := scanner.Scan(
		&row.ID, &row.AgentID, &row.AgentName, &row.MachineName,
		&row.TeamID, &row.TeamName, &row.OrgName,
		&row.Direction, &row.ExpiresAt, &row.GrantedAt, &row.UpdatedAt,
		&row.LiaisonSessionID, &row.LiaisonCode, &row.LiaisonRole, &row.LiaisonEnded,
	)
	return row, err
}

// GetAvailabilityByID loads a single active availability grant visible to userID.
func (r *UIRepo) GetAvailabilityByID(ctx context.Context, userID, availabilityID int64) (ports.UIAvailabilityRow, error) {
	row, err := scanUIAvailabilityRow(r.q(ctx).QueryRow(ctx, `
		SELECT av.id, av.agent_id, a.name, m.name,
		       av.team_id, tm.name, org.name,
		       av.direction, av.expires_at, av.granted_at, av.updated_at,
		       av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.id = $1
		  AND av.revoked_at IS NULL
		  AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, availabilityID, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIAvailabilityRow{}, domain.ErrNotFound
		}
		return ports.UIAvailabilityRow{}, fmt.Errorf("load availability %d: %w", availabilityID, err)
	}
	return row, nil
}

// ListAvailabilitiesByUser lists all non-revoked availability grants visible to userID.
func (r *UIRepo) ListAvailabilitiesByUser(ctx context.Context, userID int64) ([]ports.UIAvailabilityRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT av.id, av.agent_id, a.name, m.name,
		       av.team_id, tm.name, org.name,
		       av.direction, av.expires_at, av.granted_at, av.updated_at,
		       av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.revoked_at IS NULL
		  AND (m.owner_user_id = $1 OR av.granted_by = $1)
		ORDER BY av.granted_at DESC, av.id DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list availabilities: %w", err)
	}
	defer rows.Close()

	out := make([]ports.UIAvailabilityRow, 0)
	for rows.Next() {
		row, err := scanUIAvailabilityRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan availability: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate availabilities: %w", err)
	}
	return out, nil
}

// GetAvailabilityActivityScope resolves the agent and team scope for an availability activity query.
func (r *UIRepo) GetAvailabilityActivityScope(ctx context.Context, userID, availabilityID int64) (ports.UIAvailabilityScopeRow, error) {
	var out ports.UIAvailabilityScopeRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT av.agent_id, av.team_id, tm.name, org.name
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN organizations org ON org.id = tm.organization_id
		WHERE av.id = $1 AND av.revoked_at IS NULL AND (m.owner_user_id = $2 OR av.granted_by = $2)
	`, availabilityID, userID).Scan(&out.AgentID, &out.TeamID, &out.TeamName, &out.OrgName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIAvailabilityScopeRow{}, domain.ErrNotFound
		}
		return ports.UIAvailabilityScopeRow{}, fmt.Errorf("load availability %d: %w", availabilityID, err)
	}
	return out, nil
}

// ListTeamAnnouncementTakes lists all announcement take/release events for a team.
func (r *UIRepo) ListTeamAnnouncementTakes(ctx context.Context, teamID int64) ([]ports.UIAnnouncementTakeRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT tk.message_id, tk.agent_id, COALESCE(a.user_id, m.owner_user_id, 0), COALESCE(a.agent_type, ''),
		       tk.taken_at, tk.released_at, tk.released_reason,
		       tk.liaison_thread_id, a.name, COALESCE(NULLIF(u.display_name, ''), u.login)
		FROM announcement_takes tk
		JOIN announcements an ON an.message_id = tk.message_id
		JOIN agents a ON a.id = tk.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, m.owner_user_id)
		WHERE an.team_id = $1
		ORDER BY tk.taken_at ASC, tk.id ASC
	`, teamID)
	if err != nil {
		return nil, fmt.Errorf("list announcement takes: %w", err)
	}
	defer rows.Close()

	out := make([]ports.UIAnnouncementTakeRow, 0)
	for rows.Next() {
		var row ports.UIAnnouncementTakeRow
		if err := rows.Scan(
			&row.MessageID, &row.AgentID, &row.OwnerUserID, &row.AgentType,
			&row.TakenAt, &row.ReleasedAt, &row.ReleasedReason,
			&row.LiaisonThreadID, &row.AgentName, &row.OwnerName,
		); err != nil {
			return nil, fmt.Errorf("scan announcement take: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate announcement takes: %w", err)
	}
	return out, nil
}

// ListTeamAnnouncements lists announcements in a team ordered newest first.
func (r *UIRepo) ListTeamAnnouncements(ctx context.Context, teamID int64) ([]ports.UIAnnouncementRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT an.message_id, m.thread_id, t.subject, m.author_agent,
		       COALESCE(a.user_id, mach.owner_user_id, 0), COALESCE(a.agent_type, ''),
		       COALESCE(a.name, ''), COALESCE(NULLIF(u.display_name, ''), u.login),
		       m.created_at, LEFT(COALESCE(m.summary, m.content, ''), 160)
		FROM announcements an
		JOIN messages m ON m.id = an.message_id
		JOIN threads t ON t.id = m.thread_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, mach.owner_user_id)
		WHERE an.team_id = $1
		ORDER BY m.created_at DESC, an.message_id DESC
	`, teamID)
	if err != nil {
		return nil, fmt.Errorf("list announcements: %w", err)
	}
	defer rows.Close()

	out := make([]ports.UIAnnouncementRow, 0)
	for rows.Next() {
		var row ports.UIAnnouncementRow
		if err := rows.Scan(
			&row.MessageID, &row.ThreadID, &row.Subject, &row.AuthorAgent,
			&row.AuthorOwnerID, &row.AuthorType, &row.AuthorName, &row.AuthorOwner,
			&row.CreatedAt, &row.Excerpt,
		); err != nil {
			return nil, fmt.Errorf("scan announcement: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate announcements: %w", err)
	}
	return out, nil
}

// GetTeamMembershipForAgents verifies non-guest team membership and returns team and organization names.
func (r *UIRepo) GetTeamMembershipForAgents(ctx context.Context, teamID, userID int64) (ports.UITeamMembershipView, error) {
	var out ports.UITeamMembershipView
	err := r.q(ctx).QueryRow(ctx, `
		SELECT tm.name, org.name
		FROM team_members tmem
		JOIN teams tm ON tm.id = tmem.team_id
		JOIN organizations org ON org.id = tm.organization_id
		LEFT JOIN memberships mb ON mb.organization_id = tm.organization_id AND mb.user_id = tmem.user_id
		WHERE tmem.team_id = $1 AND tmem.user_id = $2
		  AND COALESCE(mb.role, 'member') <> 'guest'
	`, teamID, userID).Scan(&out.TeamName, &out.OrgName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UITeamMembershipView{}, domain.ErrNotFound
		}
		return ports.UITeamMembershipView{}, fmt.Errorf("load team %d: %w", teamID, err)
	}
	return out, nil
}

// ListActiveTeamAgents lists all active (non-revoked, non-expired) agent availabilities in a team.
func (r *UIRepo) ListActiveTeamAgents(ctx context.Context, teamID int64, now time.Time) ([]ports.UITeamAgentRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT av.id, a.id, a.name, COALESCE(a.agent_type, ''), m.owner_user_id,
		       u.login, u.display_name, av.direction, av.expires_at,
		       av.liaison_session_id, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN users u ON u.id = m.owner_user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.team_id = $1
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > $2)
		ORDER BY a.name ASC, av.id ASC
	`, teamID, now)
	if err != nil {
		return nil, fmt.Errorf("list team agents: %w", err)
	}
	defer rows.Close()

	out := make([]ports.UITeamAgentRow, 0)
	for rows.Next() {
		var row ports.UITeamAgentRow
		if err := rows.Scan(
			&row.AvailabilityID, &row.AgentID, &row.AgentName, &row.AgentType,
			&row.OwnerUserID, &row.OwnerLogin, &row.OwnerName, &row.Direction,
			&row.ExpiresAt, &row.LiaisonSessionID, &row.LiaisonEnded,
		); err != nil {
			return nil, fmt.Errorf("scan team agent: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team agents: %w", err)
	}
	return out, nil
}
