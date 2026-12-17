package postgres

// MessagingRepo agent identity: handle and session resolution, human agent
// bootstrap and agent handles.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *MessagingRepo) ResolveTeamMemberAgentByHandle(ctx context.Context, teamID int64, agentName, machineName string) (domain.Agent, string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Agent
		resolvedMch string
	)
	err := q.QueryRow(ctx, `
		SELECT a.id, a.machine_id, a.agent_type, a.name, a.repo, COALESCE(a.user_id, m.owner_user_id), a.created_at, a.last_seen_at,
		       m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		JOIN team_members tm ON tm.team_id = $1 AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		WHERE lower(a.name) = lower($2)
		  AND lower(m.name) = lower($3)
		  AND m.retired_at IS NULL
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND COALESCE(mb.role, 'member') <> 'guest'
		ORDER BY a.last_seen_at DESC, a.id DESC
		LIMIT 1
	`, teamID, agentName, machineName).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt, &resolvedMch,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Agent{}, "", domain.ErrNotFound
		}
		return domain.Agent{}, "", fmt.Errorf("resolve team member agent %s@%s (team %d): %w", agentName, machineName, teamID, err)
	}
	return out, resolvedMch, nil
}

func (r *MessagingRepo) UsersShareTeam(ctx context.Context, userA, userB int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM team_members tm1
			JOIN team_members tm2 ON tm2.team_id = tm1.team_id
			JOIN teams team ON team.id = tm1.team_id
			LEFT JOIN memberships mb1 ON mb1.organization_id = team.organization_id AND mb1.user_id = tm1.user_id
			LEFT JOIN memberships mb2 ON mb2.organization_id = team.organization_id AND mb2.user_id = tm2.user_id
			WHERE tm1.user_id = $1
			  AND tm2.user_id = $2
			  AND COALESCE(mb1.role, 'member') <> 'guest'
			  AND COALESCE(mb2.role, 'member') <> 'guest'
		)
	`, userA, userB).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check shared team (%d, %d): %w", userA, userB, err)
	}
	return exists, nil
}

func (r *MessagingRepo) ResolveAgentByHandle(ctx context.Context, ownerUserID int64, agentName, machineName string) (domain.Agent, string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Agent
		resolvedMch string
	)
	err := q.QueryRow(ctx, `
		SELECT a.id, a.machine_id, a.agent_type, a.name, a.repo, COALESCE(a.user_id, m.owner_user_id), a.created_at, a.last_seen_at,
		       m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE lower(a.name) = lower($1)
		  AND (lower(m.name) = lower($2) OR (lower($2) = 'agora' AND a.agent_type IN ('human', 'humain')))
		  AND m.retired_at IS NULL
		  AND (
			m.owner_user_id = $3
			OR EXISTS (
				SELECT 1
				FROM availabilities av
				JOIN team_members tm ON tm.team_id = av.team_id
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE av.agent_id = a.id
				  AND av.revoked_at IS NULL
				  AND (av.expires_at IS NULL OR av.expires_at > now())
				  AND tm.user_id = $3
				  AND COALESCE(mb.role, 'member') <> 'guest'
			)
			OR (a.agent_type IN ('human', 'humain') AND EXISTS (
				SELECT 1
				FROM team_members tm1
				JOIN team_members tm2 ON tm2.team_id = tm1.team_id
				JOIN teams team ON team.id = tm1.team_id
				LEFT JOIN memberships mb1 ON mb1.organization_id = team.organization_id AND mb1.user_id = tm1.user_id
				LEFT JOIN memberships mb2 ON mb2.organization_id = team.organization_id AND mb2.user_id = tm2.user_id
				WHERE tm1.user_id = $3
				  AND tm2.user_id = a.user_id
				  AND COALESCE(mb1.role, 'member') <> 'guest'
				  AND COALESCE(mb2.role, 'member') <> 'guest'
			))
		  )
		ORDER BY
		  CASE WHEN lower($2) = 'agora' AND a.agent_type IN ('human', 'humain') THEN 0 ELSE 1 END ASC,
		  CASE WHEN lower($2) = 'agora' AND a.agent_type IN ('human', 'humain') THEN a.id ELSE 0 END ASC,
		  CASE WHEN m.owner_user_id = $3 THEN 0 ELSE 1 END ASC,
		  a.last_seen_at DESC
		LIMIT 1
	`, agentName, machineName, ownerUserID).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt, &resolvedMch,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Agent{}, "", domain.ErrNotFound
		}
		return domain.Agent{}, "", fmt.Errorf("resolve agent %s@%s: %w", agentName, machineName, err)
	}
	return out, resolvedMch, nil
}

func (r *MessagingRepo) ResolveSessionByCode(ctx context.Context, ownerUserID int64, code string) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanSessionDetail(q.QueryRow(ctx, sessionDetailSelect+`
		WHERE lower(s.code) = lower($1)
		  AND (
			m.owner_user_id = $2
			OR EXISTS (
				SELECT 1
				FROM availabilities av
				JOIN team_members tm ON tm.team_id = av.team_id
				JOIN team_members owner_tm ON owner_tm.team_id = av.team_id AND owner_tm.user_id = m.owner_user_id
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				LEFT JOIN memberships owner_mb ON owner_mb.organization_id = team.organization_id AND owner_mb.user_id = owner_tm.user_id
				WHERE av.agent_id = s.agent_id
				  AND av.liaison_session_id = s.id
				  AND av.revoked_at IS NULL
				  AND (av.expires_at IS NULL OR av.expires_at > now())
				  AND tm.user_id = $2
				  AND COALESCE(mb.role, 'member') <> 'guest'
				  AND COALESCE(owner_mb.role, 'member') <> 'guest'
			)
		  )
		LIMIT 1
	`, code, ownerUserID))
}

// ListLiveSessionsByAgent returns the sessions of an agent that have not ended,
// most recently started first.
func (r *MessagingRepo) ListLiveSessionsByAgent(ctx context.Context, ownerUserID, agentID int64) ([]domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, sessionDetailSelect+`
		WHERE s.agent_id = $2
		  AND (s.ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch')))
		  AND (
			m.owner_user_id = $1
			OR EXISTS (
				SELECT 1
				FROM availabilities av
				JOIN team_members tm ON tm.team_id = av.team_id
				JOIN team_members owner_tm ON owner_tm.team_id = av.team_id AND owner_tm.user_id = m.owner_user_id
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				LEFT JOIN memberships owner_mb ON owner_mb.organization_id = team.organization_id AND owner_mb.user_id = owner_tm.user_id
				WHERE av.agent_id = s.agent_id
				  AND av.liaison_session_id = s.id
				  AND av.revoked_at IS NULL
				  AND (av.expires_at IS NULL OR av.expires_at > now())
				  AND tm.user_id = $1
				  AND COALESCE(mb.role, 'member') <> 'guest'
				  AND COALESCE(owner_mb.role, 'member') <> 'guest'
			)
		  )
		ORDER BY s.started_at DESC, s.id DESC
	`, ownerUserID, agentID)
	if err != nil {
		return nil, fmt.Errorf("list live sessions for agent %d: %w", agentID, err)
	}
	defer rows.Close()
	var out []domain.SessionDetail
	for rows.Next() {
		d, err := scanSessionDetail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *MessagingRepo) EnsureHumanAgent(ctx context.Context, user domain.User, now time.Time) (domain.Agent, error) {
	q := QuerierFromContext(ctx, r.pool)
	var existing domain.Agent
	err := q.QueryRow(ctx, `
		SELECT a.id, a.machine_id, a.agent_type, a.name, a.repo, a.user_id, a.created_at, a.last_seen_at
		FROM agents a
		WHERE a.user_id = $1 AND a.agent_type IN ('human', 'humain')
		ORDER BY a.id ASC
		LIMIT 1
	`, user.ID).Scan(
		&existing.ID, &existing.MachineID, &existing.AgentType, &existing.Name, &existing.Repo,
		&existing.UserID, &existing.CreatedAt, &existing.LastSeenAt,
	)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Agent{}, fmt.Errorf("lookup human agent for user %d: %w", user.ID, err)
	}

	var machineID int64
	err = q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'agora', 'application', $2, TRUE, $3)
		ON CONFLICT (owner_user_id, name) DO UPDATE
		SET is_interface = TRUE
		RETURNING id
	`, user.ID, user.PlatformAdmin, now).Scan(&machineID)
	if err != nil {
		return domain.Agent{}, fmt.Errorf("ensure human interface machine for user %d: %w", user.ID, err)
	}

	var out domain.Agent
	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
		ON CONFLICT (machine_id, name) DO UPDATE
		SET last_seen_at = EXCLUDED.last_seen_at,
		    user_id = COALESCE(agents.user_id, EXCLUDED.user_id)
		RETURNING id, machine_id, agent_type, name, repo, user_id, created_at, last_seen_at
	`, machineID, user.Login, user.ID, now).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt,
	)
	if err != nil {
		return domain.Agent{}, fmt.Errorf("ensure human agent for user %d: %w", user.ID, err)
	}
	return out, nil
}

func (r *MessagingRepo) GetAgentHandle(ctx context.Context, agentID int64) (string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var agentName, machineName, agentType string
	err := q.QueryRow(ctx, `
		SELECT a.name, m.name, a.agent_type
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, agentID).Scan(&agentName, &machineName, &agentType)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domain.ErrNotFound
		}
		return "", fmt.Errorf("get agent handle %d: %w", agentID, err)
	}
	if agentType == "human" {
		return agentName + "@agora", nil
	}
	return agentName + "@" + machineName, nil
}

func (r *MessagingRepo) GetAgentHandles(ctx context.Context, agentIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string)
	if len(agentIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.name, m.name, a.agent_type
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = ANY($1::bigint[])
	`, agentIDs)
	if err != nil {
		return nil, fmt.Errorf("get agent handles: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id          int64
			agentName   string
			machineName string
			agentType   string
		)
		if err := rows.Scan(&id, &agentName, &machineName, &agentType); err != nil {
			return nil, fmt.Errorf("scan agent handle: %w", err)
		}
		if agentType == "human" {
			out[id] = agentName + "@agora"
		} else {
			out[id] = agentName + "@" + machineName
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agent handles: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) GetAgentOwnerUserID(ctx context.Context, agentID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerUserID int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(a.user_id, m.owner_user_id, 0)
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, agentID).Scan(&ownerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get agent owner user id %d: %w", agentID, err)
	}
	return ownerUserID, nil
}
