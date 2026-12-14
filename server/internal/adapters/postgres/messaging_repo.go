package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// MessagingRepo implements ports.MessagingRepository backed by PostgreSQL.
type MessagingRepo struct {
	pool *pgxpool.Pool
}

var _ ports.MessagingRepository = (*MessagingRepo)(nil)

// NewMessagingRepo creates a MessagingRepo bound to pool.
func NewMessagingRepo(pool *pgxpool.Pool) *MessagingRepo {
	return &MessagingRepo{pool: pool}
}

func (r *MessagingRepo) ListUserTeamIDs(ctx context.Context, userID int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tm.team_id
		FROM team_members tm
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		WHERE tm.user_id = $1
		  AND COALESCE(mb.role, 'member') <> 'guest'
		ORDER BY tm.team_id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list team IDs for user %d: %w", userID, err)
	}
	defer rows.Close()

	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan team ID: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team IDs: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) IsTeamMember(ctx context.Context, teamID, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM team_members tm
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE tm.team_id = $1 AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'
		)
	`, teamID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check team membership (%d, %d): %w", teamID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveAvailability(ctx context.Context, agentID, teamID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM availabilities av
			JOIN agents a ON a.id = av.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE av.agent_id = $1
			  AND av.team_id = $2
			  AND av.revoked_at IS NULL
			  AND (av.expires_at IS NULL OR av.expires_at > now())
			  AND COALESCE(mb.role, 'member') <> 'guest'
		)
	`, agentID, teamID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active availability (%d, %d): %w", agentID, teamID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveLiaisonAvailability(
	ctx context.Context,
	agentID, teamID int64,
	sessionID *int64,
	direction string,
) (bool, error) {
	if sessionID == nil || *sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM availabilities av
			JOIN agents a ON a.id = av.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE av.agent_id = $1
			  AND av.team_id = $2
			  AND av.liaison_session_id = $3
			  AND av.revoked_at IS NULL
			  AND (av.expires_at IS NULL OR av.expires_at > now())
			  AND COALESCE(mb.role, 'member') <> 'guest'
			  AND (
				$4 = '' OR $4 = 'any'
				OR ($4 = 'open' AND av.direction IN ('open', 'both'))
				OR ($4 = 'listen' AND av.direction IN ('listen', 'both'))
			  )
		)
	`, agentID, teamID, *sessionID, direction).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active liaison availability (%d, %d, %d): %w", agentID, teamID, *sessionID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) GetActiveListeningLiaison(
	ctx context.Context,
	agentID, teamID int64,
) (sessionID *int64, sessionCode, sessionRole string, ended, found bool, err error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		lsid     *int64
		sCode    *string
		sRole    *string
		sEndedAt *time.Time
	)
	qErr := q.QueryRow(ctx, `
		SELECT av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.agent_id = $1
		  AND av.team_id = $2
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > now())
		  AND av.direction IN ('listen', 'both')
		  AND COALESCE(mb.role, 'member') <> 'guest'
		LIMIT 1
	`, agentID, teamID).Scan(&lsid, &sCode, &sRole, &sEndedAt)
	if qErr != nil {
		if errors.Is(qErr, pgx.ErrNoRows) {
			return nil, "", "", false, false, nil
		}
		return nil, "", "", false, false, fmt.Errorf("get active listening liaison (%d, %d): %w", agentID, teamID, qErr)
	}
	if sCode != nil {
		sessionCode = *sCode
	}
	if sRole != nil {
		sessionRole = *sRole
	}
	return lsid, sessionCode, sessionRole, sEndedAt != nil, true, nil
}

func (r *MessagingRepo) ResolveTeamAvailabilityByID(
	ctx context.Context,
	availabilityID, teamID int64,
) (domain.Agent, string, *int64, string, string, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Agent
		resolvedMch string
		lsid        *int64
		sCode       *string
		sRole       *string
		sEndedAt    *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT a.id, a.machine_id, a.agent_type, a.name, a.repo,
		       COALESCE(a.user_id, m.owner_user_id), a.created_at, a.last_seen_at,
		       m.name, av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.id = $1
		  AND av.team_id = $2
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > now())
		  AND av.direction IN ('listen', 'both')
		  AND m.retired_at IS NULL
		  AND COALESCE(mb.role, 'member') <> 'guest'
		LIMIT 1
	`, availabilityID, teamID).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt,
		&resolvedMch, &lsid, &sCode, &sRole, &sEndedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Agent{}, "", nil, "", "", false, domain.ErrNotFound
		}
		return domain.Agent{}, "", nil, "", "", false, fmt.Errorf("resolve availability %d (team %d): %w", availabilityID, teamID, err)
	}
	code := ""
	if sCode != nil {
		code = *sCode
	}
	role := ""
	if sRole != nil {
		role = *sRole
	}
	return out, resolvedMch, lsid, code, role, sEndedAt != nil, nil
}

func (r *MessagingRepo) UserHasAdmittedAgentInThread(ctx context.Context, threadID, userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM threads t
			JOIN thread_participants tp ON tp.thread_id = t.id
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE t.id = $1
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND m.owner_user_id = $2
			  AND (
				(t.scope = 'personal' AND t.owner_user_id = $2)
				OR (
					t.scope = 'team'
					AND t.team_id IS NOT NULL
					AND tp.session_id IS NOT NULL
					AND EXISTS (
						SELECT 1
						FROM availabilities av
						JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE av.agent_id = a.id
						  AND av.team_id = t.team_id
						  AND av.liaison_session_id = tp.session_id
						  AND av.revoked_at IS NULL
						  AND (av.expires_at IS NULL OR av.expires_at > now())
						  AND COALESCE(mb.role, 'member') <> 'guest'
					)
				)
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check admitted agent in thread (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) UserIsHumanParticipantInThread(ctx context.Context, threadID, userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM threads t
			JOIN thread_participants tp ON tp.thread_id = t.id
			JOIN agents a ON a.id = tp.agent_id
			WHERE t.id = $1
			  AND a.agent_type IN ('human', 'humain')
			  AND a.user_id = $2
			  AND (
				(t.scope = 'personal' AND t.owner_user_id = $2)
				OR (
					t.scope = 'team'
					AND t.team_id IS NOT NULL
					AND EXISTS (
						SELECT 1 FROM team_members tm
						WHERE tm.team_id = t.team_id AND tm.user_id = $2
					)
				)
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check human participant in thread (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveThreadAgentGrant(ctx context.Context, threadID, agentID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM thread_agent_grants g
			JOIN threads t ON t.id = g.thread_id
			WHERE g.thread_id = $1
			  AND g.agent_id = $2
			  AND g.revoked_at IS NULL
			  AND t.state = 'open'
		)
	`, threadID, agentID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active thread agent grant (%d, %d): %w", threadID, agentID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) GrantThreadAgent(ctx context.Context, threadID, agentID, grantedBy int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO thread_agent_grants (thread_id, agent_id, granted_by, granted_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (thread_id, agent_id) WHERE revoked_at IS NULL DO NOTHING
	`, threadID, agentID, grantedBy, at)
	if err != nil {
		return fmt.Errorf("grant thread agent (%d, %d): %w", threadID, agentID, err)
	}
	return nil
}

func (r *MessagingRepo) RevokeThreadAgentGrants(ctx context.Context, threadID int64, revokedBy *int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE thread_agent_grants
		SET revoked_at = $2, revoked_by = $3
		WHERE thread_id = $1 AND revoked_at IS NULL
	`, threadID, at, revokedBy)
	if err != nil {
		return fmt.Errorf("revoke thread agent grants (%d): %w", threadID, err)
	}
	return nil
}

func (r *MessagingRepo) UpsertTeamAvailability(
	ctx context.Context,
	agentID, teamID int64,
	direction string,
	grantedBy int64,
	liaisonSessionID *int64,
	at time.Time,
) error {
	q := QuerierFromContext(ctx, r.pool)
	if direction != "listen" && direction != "open" && direction != "both" {
		direction = "listen"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (agent_id, team_id) WHERE revoked_at IS NULL DO UPDATE
		SET direction = EXCLUDED.direction,
		    updated_at = EXCLUDED.granted_at,
		    liaison_session_id = COALESCE(EXCLUDED.liaison_session_id, availabilities.liaison_session_id)
	`, agentID, teamID, direction, grantedBy, at, liaisonSessionID)
	if err != nil {
		return fmt.Errorf("upsert team availability (%d, %d): %w", agentID, teamID, err)
	}
	return nil
}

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

func (r *MessagingRepo) CreateThread(ctx context.Context, t domain.Thread) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	threadType := t.Type
	if threadType == "" {
		threadType = "closed"
	}
	state := t.State
	if state == "" {
		state = domain.ThreadStateOpen
	}
	mandateMode := t.MandateMode
	if mandateMode == "" {
		mandateMode = "floating"
	}
	teamVis := t.TeamVisibility
	if teamVis == "" {
		teamVis = "team"
	}
	access := t.Access
	if access == "" {
		access = domain.ThreadAccessInvitation
	}
	var (
		goalParam           any
		goalReviewedAtParam any
		goalReviewedByParam any
		quoteParam          any
	)
	if t.Goal != "" {
		goalParam = t.Goal
		if t.GoalReviewedAt != nil && !t.GoalReviewedAt.IsZero() {
			goalReviewedAtParam = t.GoalReviewedAt.UTC()
		} else if !t.CreatedAt.IsZero() {
			goalReviewedAtParam = t.CreatedAt.UTC()
		}
		if strings.TrimSpace(t.GoalReviewedBy) != "" {
			goalReviewedByParam = strings.TrimSpace(t.GoalReviewedBy)
		}
	}
	if t.HumanQuote != "" {
		quoteParam = t.HumanQuote
	}

	row := q.QueryRow(ctx, `
		INSERT INTO threads (
			type, subject, created_by, created_session, created_at,
			state, last_activity_at, mandate_mode, mandate_holder, mandate_since, mandate_session,
			refers_to, human_quote, goal, goal_reviewed_at, goal_reviewed_by,
			scope, owner_user_id, team_id, team_visibility,
			access, creator_absent
		)
		VALUES (
			$1, $2, $3, $4, $5,
			$6, $5, $7, $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19,
			$20, $21
		)
		RETURNING `+threadColumns,
		threadType, t.Subject, t.CreatedBy, t.CreatedSession, t.CreatedAt,
		state, mandateMode, t.MandateHolder, t.MandateSince, t.MandateSession,
		t.RefersTo, quoteParam, goalParam, goalReviewedAtParam, goalReviewedByParam,
		t.Scope, t.OwnerUserID, t.TeamID, teamVis,
		access, t.CreatorAbsent,
	)
	return scanThread(row)
}

func (r *MessagingRepo) GetThread(ctx context.Context, threadID int64) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanThread(q.QueryRow(ctx, `SELECT `+threadColumns+` FROM threads WHERE id = $1`, threadID))
}

func (r *MessagingRepo) LockThread(ctx context.Context, threadID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	var lockedID int64
	if err := q.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, threadID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock thread %d: %w", threadID, err)
	}
	return nil
}

// threadListScopeWhere is the WHERE clause of the thread list (ListThreads, ListThreadIDs):
// the threads the caller may see, by state and, for a session, by participation. Parameters:
// $1 platform admin, $2 owner user, $3 team IDs, $4 agent, $5 state, $6 participant only,
// $7 participant session.
const threadListScopeWhere = `
		WHERE (
			(t.scope = 'personal' AND t.owner_user_id = $2)
			OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
				(COALESCE(t.team_visibility, 'team') = 'team' AND ($1::boolean OR t.team_id = ANY($3::bigint[])))
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $2
					WHERE tp.thread_id = t.id
					  AND pa.agent_type IN ('human', 'humain')
					  AND pa.user_id = $2
				)
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN machines pm ON pm.id = pa.machine_id
					JOIN availabilities av ON av.agent_id = pa.id
					                       AND av.team_id = t.team_id
					                       AND av.liaison_session_id = tp.session_id
					                       AND av.revoked_at IS NULL
					                       AND (av.expires_at IS NULL OR av.expires_at > now())
					JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = pm.owner_user_id
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tp.thread_id = t.id
					  AND pa.agent_type NOT IN ('human', 'humain')
					  AND pm.owner_user_id = $2
					  AND tp.session_id IS NOT NULL
					  AND COALESCE(mb.role, 'member') <> 'guest'
				)
				OR ($4::bigint > 0 AND EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN thread_agent_grants g ON g.thread_id = t.id AND g.agent_id = tp.agent_id AND g.revoked_at IS NULL
					WHERE tp.thread_id = t.id
					  AND tp.agent_id = $4
					  AND (tp.session_id IS NULL OR tp.session_id = $7)
					  AND t.state = 'open'
				))
			))
		)
		AND ($5::text = '' OR t.state = $5)
		AND (
			NOT $6::boolean
			OR (
				EXISTS (
					SELECT 1 FROM thread_participants tp
					WHERE tp.thread_id = t.id
					  AND tp.agent_id = $4
					  AND (tp.session_id IS NULL OR tp.session_id = $7)
				)
				AND (
					(t.scope = 'personal' AND t.owner_user_id = $2)
					OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
						($7::bigint > 0 AND EXISTS (
							SELECT 1
							FROM availabilities av
							JOIN agents a ON a.id = av.agent_id
							JOIN machines m ON m.id = a.machine_id
							JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
							JOIN teams team ON team.id = tm.team_id
							LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
							WHERE av.agent_id = $4
							  AND av.team_id = t.team_id
							  AND av.liaison_session_id = $7
							  AND av.revoked_at IS NULL
							  AND (av.expires_at IS NULL OR av.expires_at > now())
							  AND COALESCE(mb.role, 'member') <> 'guest'
						))
						OR EXISTS (
							SELECT 1 FROM thread_agent_grants g
							WHERE g.thread_id = t.id AND g.agent_id = $4 AND g.revoked_at IS NULL AND t.state = 'open'
						)
					))
				)
			)
		)
`

// ListThreadIDs returns the IDs of every thread the filter's caller may see (the thread
// list's scope and state; limit and cursors ignored), in the list's order.
func (r *MessagingRepo) ListThreadIDs(ctx context.Context, filter domain.ThreadFilter) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	teamIDs := filter.TeamIDs
	if teamIDs == nil {
		teamIDs = []int64{}
	}
	rows, err := q.Query(ctx, `SELECT t.id FROM threads t `+threadListScopeWhere+`
		ORDER BY t.last_activity_at DESC, t.id DESC`,
		filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list thread ids: %w", err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan thread id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread ids: %w", err)
	}
	return ids, nil
}

func (r *MessagingRepo) ListThreads(ctx context.Context, filter domain.ThreadFilter) ([]domain.Thread, int, error) {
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

	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM threads t `+threadListScopeWhere,
		filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count threads: %w", err)
	}

	var (
		afterAt  *time.Time
		beforeAt *time.Time
	)
	if filter.AfterID > 0 {
		var ts time.Time
		if err := q.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, filter.AfterID).Scan(&ts); err == nil {
			afterAt = &ts
		}
	}
	if filter.BeforeID > 0 {
		var ts time.Time
		if err := q.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, filter.BeforeID).Scan(&ts); err == nil {
			beforeAt = &ts
		}
	}

	rows, err := q.Query(ctx, `
		SELECT `+threadColumnsPrefixed+`
		FROM threads t
		`+threadListScopeWhere+`
		  AND (
			$8::bigint = 0
			OR ($9::timestamptz IS NOT NULL AND (t.last_activity_at, t.id) < ($9, $8))
			OR ($9::timestamptz IS NULL AND t.id < $8)
		  )
		  AND (
			$10::bigint = 0
			OR ($11::timestamptz IS NOT NULL AND (t.last_activity_at, t.id) < ($11, $10))
			OR ($11::timestamptz IS NULL AND t.id < $10)
		  )
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $12
	`, filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
		filter.AfterID, afterAt, filter.BeforeID, beforeAt, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list threads: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Thread, 0)
	for rows.Next() {
		item, err := scanThread(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate threads: %w", err)
	}
	return out, total, nil
}

func (r *MessagingRepo) UpdateThreadLastActivity(ctx context.Context, threadID int64, lastMessageID *int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = COALESCE($2, last_message_id),
		    last_activity_at = GREATEST(last_activity_at, $3)
		WHERE id = $1
	`, threadID, lastMessageID, at)
	if err != nil {
		return fmt.Errorf("update thread %d last activity: %w", threadID, err)
	}
	return nil
}

func (r *MessagingRepo) CloseThread(ctx context.Context, threadID int64, closedByAgentID int64, reason, conclusion string, at time.Time) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		UPDATE threads
		SET state = 'closed',
		    closed_at = $2,
		    closed_by = $3,
		    closed_reason = $4,
		    conclusion = $5,
		    last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1 AND state = 'open'
		RETURNING `+threadColumns,
		threadID, at, closedByAgentID, reason, conclusion,
	)
	updated, err := scanThread(row)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Thread{}, lostThreadTransition(ctx, q, threadID, domain.ThreadStateClosed)
	}
	return updated, err
}

func (r *MessagingRepo) ReopenThread(ctx context.Context, threadID int64, at time.Time) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		UPDATE threads
		SET state = 'open',
		    closed_at = NULL,
		    closed_by = NULL,
		    closed_reason = NULL,
		    reopened_at = $2,
		    last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1 AND state = 'closed'
		RETURNING `+threadColumns,
		threadID, at,
	)
	updated, err := scanThread(row)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Thread{}, lostThreadTransition(ctx, q, threadID, domain.ThreadStateOpen)
	}
	return updated, err
}

// lostThreadTransition resolves a guarded state transition that matched no row:
// the thread is gone (ErrNotFound) or its state changed since the caller
// validated it, in which case the re-read state is turned into the matching
// 409 refusal instead of overwriting the newer state.
func lostThreadTransition(ctx context.Context, q Querier, threadID int64, target string) error {
	var current string
	err := q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, threadID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("re-read state of thread %d: %w", threadID, err)
	}
	return domain.RefuseLostThreadTransition(current, target)
}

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

func (r *MessagingRepo) CreateMessage(ctx context.Context, m domain.Message) (domain.Message, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		summaryParam any
		eventParam   any
		eventData    any
		displayParam any
		optionsParam any
	)
	if m.Summary != "" {
		summaryParam = m.Summary
	}
	if m.Event != "" {
		eventParam = m.Event
	}
	if len(m.EventData) > 0 {
		eventData = m.EventData
	}
	if m.Display != "" {
		displayParam = m.Display
	}
	if len(m.Options) > 0 {
		optionsParam = m.Options
	}

	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			author_agent, author_session, caused_by_agent, caused_by_session,
			content, summary, reply_to, reply_to_defaulted,
			event, event_data, display, options, recommended, created_at
		)
		VALUES (
			$1, $2, $3, $4,
			$5, $6, $7, $8,
			$9, $10, $11, $12,
			$13, $14, $15, $16, $17, $18
		)
		RETURNING id
	`, m.ThreadID, m.OwnerUserID, m.TeamID, m.Kind,
		m.AuthorAgent, m.AuthorSession, m.CausedByAgent, m.CausedBySession,
		m.Content, summaryParam, m.ReplyTo, m.ReplyToDefaulted,
		eventParam, eventData, displayParam, optionsParam, m.Recommended, m.CreatedAt,
	).Scan(&id)
	if err != nil {
		return domain.Message{}, fmt.Errorf("insert message in thread %d: %w", m.ThreadID, err)
	}
	return r.GetMessage(ctx, id)
}

func (r *MessagingRepo) AttachFilesToMessage(
	ctx context.Context,
	threadID, messageID, authorAgentID int64,
	isOperator bool,
	attachmentIDs []int64,
) ([]domain.MessageFile, error) {
	if len(attachmentIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	files := make([]domain.MessageFile, 0, len(attachmentIDs))
	for i, attID := range attachmentIDs {
		var (
			id          int64
			attThreadID int64
			attMsgID    *int64
			name        string
			contentType string
			sizeBytes   int64
			createdBy   int64
			archivedAt  *time.Time
		)
		err := q.QueryRow(ctx, `
			SELECT id, thread_id, message_id, name, content_type, size_bytes, created_by, archived_at
			FROM attachments
			WHERE id = $1
			FOR UPDATE
		`, attID).Scan(&id, &attThreadID, &attMsgID, &name, &contentType, &sizeBytes, &createdBy, &archivedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, domain.InvalidInput(
					apiv3.CodeFileNotAttachable,
					fmt.Sprintf("Attachment %d was not found.", attID),
					"Upload the file to this thread first and pass its attachment ID.",
				)
			}
			return nil, fmt.Errorf("lock attachment %d: %w", attID, err)
		}
		if attThreadID != threadID {
			return nil, domain.InvalidInput(
				apiv3.CodeFileNotAttachable,
				fmt.Sprintf("Attachment %d belongs to another thread.", attID),
				"Only attach files uploaded to the same thread.",
			)
		}
		if archivedAt != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeFileNotAttachable,
				fmt.Sprintf("Attachment %d is archived and cannot be attached.", attID),
				"Restore the file or upload a new one before attaching it.",
			)
		}
		if !isOperator && createdBy != authorAgentID {
			return nil, domain.InvalidInput(
				apiv3.CodeFileNotAttachable,
				fmt.Sprintf("Attachment %d was uploaded by another agent.", attID),
				"Only attach files that you uploaded yourself.",
			)
		}
		if attMsgID != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeFileNotAttachable,
				fmt.Sprintf("Attachment %d is already carried by another message.", attID),
				"Upload the file with carrier=false and attach it to a single message.",
			)
		}
		var alreadyLinked bool
		if err := q.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM message_files WHERE attachment_id = $1)
		`, attID).Scan(&alreadyLinked); err != nil {
			return nil, fmt.Errorf("check message_files for attachment %d: %w", attID, err)
		}
		if alreadyLinked {
			return nil, domain.InvalidInput(
				apiv3.CodeFileNotAttachable,
				fmt.Sprintf("Attachment %d is already carried by another message.", attID),
				"Each uploaded file can only be attached to one message.",
			)
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO message_files (message_id, attachment_id, position)
			VALUES ($1, $2, $3)
		`, messageID, attID, i+1); err != nil {
			return nil, fmt.Errorf("insert message_files (%d, %d): %w", messageID, attID, err)
		}
		files = append(files, domain.MessageFile{
			ID:          id,
			Name:        name,
			ContentType: contentType,
			SizeBytes:   sizeBytes,
			Archived:    false,
		})
	}
	return files, nil
}

func (r *MessagingRepo) ListMessageFiles(ctx context.Context, messageIDs []int64) (map[int64][]domain.MessageFile, error) {
	out := make(map[int64][]domain.MessageFile)
	if len(messageIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT src.message_id, att.id, att.name, att.content_type, att.size_bytes, att.archived_at IS NOT NULL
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
		ORDER BY src.message_id ASC, src.position ASC, att.id ASC
	`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list message files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var msgID int64
		var f domain.MessageFile
		if err := rows.Scan(&msgID, &f.ID, &f.Name, &f.ContentType, &f.SizeBytes, &f.Archived); err != nil {
			return nil, fmt.Errorf("scan message file: %w", err)
		}
		out[msgID] = append(out[msgID], f)
	}
	return out, rows.Err()
}

func (r *MessagingRepo) GetMessage(ctx context.Context, messageID int64) (domain.Message, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanMessage(q.QueryRow(ctx, messageSelect+` WHERE msg.id = $1`, messageID))
}

func (r *MessagingRepo) ListMessages(ctx context.Context, filter domain.MessageFilter) ([]domain.Message, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	limit := filter.Limit
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax+1 {
		limit = apiv3.PageLimitMax + 1
	}

	const baseWhere = `
		WHERE msg.thread_id = $1
		  AND msg.id >= $2
	`
	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM messages msg `+baseWhere,
		filter.ThreadID, filter.ReadsFrom,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count messages in thread %d: %w", filter.ThreadID, err)
	}

	orderClause := `ORDER BY msg.id ASC`
	if filter.BeforeID > 0 {
		orderClause = `ORDER BY msg.id DESC`
	}

	rows, err := q.Query(ctx, messageSelect+baseWhere+`
		  AND ($3::bigint = 0 OR msg.id > $3)
		  AND ($4::bigint = 0 OR msg.id < $4)
		`+orderClause+`
		LIMIT $5
	`, filter.ThreadID, filter.ReadsFrom, filter.AfterID, filter.BeforeID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list messages in thread %d: %w", filter.ThreadID, err)
	}
	defer rows.Close()

	out := make([]domain.Message, 0)
	for rows.Next() {
		item, err := scanMessage(rows)
		if err != nil {
			return nil, 0, err
		}
		if item.ArchivedAt != nil && !filter.IncludeHidden {
			item.Content = ""
			item.Summary = ""
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate messages: %w", err)
	}
	if filter.BeforeID > 0 && len(out) > 1 {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, total, nil
}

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

	var total int
	if err := q.QueryRow(ctx,
		`SELECT COUNT(*) FROM messages msg JOIN threads t ON t.id = msg.thread_id `+baseWhere,
		filter.AgentID, filter.SessionID, onlyOpen, filter.PlatformAdmin, filter.OwnerUserID, teamIDs,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count my requests for agent %d: %w", filter.AgentID, err)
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
			return nil, 0, fmt.Errorf("scan my request: %w", err)
		}
		out = append(out, domain.MyRequestItem{
			Message:       msg,
			ThreadSubject: threadSubject,
			ThreadType:    threadType,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate my requests: %w", err)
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

func (r *MessagingRepo) AddReaction(ctx context.Context, rx domain.Reaction) (domain.Reaction, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Reaction
	var err error
	if rx.SessionID != nil {
		err = q.QueryRow(ctx, `
			INSERT INTO reactions (message_id, thread_id, user_id, agent_id, session_id, emoji, created_at)
			VALUES ($1, $2, NULL, $3, $4, $5, $6)
			ON CONFLICT (message_id, session_id, emoji) WHERE session_id IS NOT NULL DO NOTHING
			RETURNING id, message_id, thread_id, user_id, agent_id, session_id, emoji, created_at
		`, rx.MessageID, rx.ThreadID, rx.AgentID, rx.SessionID, rx.Emoji, rx.CreatedAt).Scan(
			&out.ID, &out.MessageID, &out.ThreadID, &out.UserID, &out.AgentID, &out.SessionID, &out.Emoji, &out.CreatedAt,
		)
	} else {
		err = q.QueryRow(ctx, `
			INSERT INTO reactions (message_id, thread_id, user_id, agent_id, session_id, emoji, created_at)
			VALUES ($1, $2, $3, $4, NULL, $5, $6)
			ON CONFLICT (message_id, user_id, emoji) WHERE user_id IS NOT NULL DO NOTHING
			RETURNING id, message_id, thread_id, user_id, agent_id, session_id, emoji, created_at
		`, rx.MessageID, rx.ThreadID, rx.UserID, rx.AgentID, rx.Emoji, rx.CreatedAt).Scan(
			&out.ID, &out.MessageID, &out.ThreadID, &out.UserID, &out.AgentID, &out.SessionID, &out.Emoji, &out.CreatedAt,
		)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return rx, false, nil
		}
		return domain.Reaction{}, false, fmt.Errorf("add reaction on message %d: %w", rx.MessageID, err)
	}
	return out, true, nil
}

func (r *MessagingRepo) RemoveReaction(ctx context.Context, messageID int64, userID *int64, sessionID *int64, emoji string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		tag interface{ RowsAffected() int64 }
		err error
	)
	if sessionID != nil {
		tag, err = q.Exec(ctx, `
			DELETE FROM reactions
			WHERE message_id = $1 AND session_id = $2 AND emoji = $3
		`, messageID, *sessionID, emoji)
	} else if userID != nil {
		tag, err = q.Exec(ctx, `
			DELETE FROM reactions
			WHERE message_id = $1 AND user_id = $2 AND emoji = $3
		`, messageID, *userID, emoji)
	} else {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove reaction on message %d: %w", messageID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *MessagingRepo) ListReactionsByMessages(ctx context.Context, messageIDs []int64) (map[int64][]domain.Reaction, error) {
	out := make(map[int64][]domain.Reaction)
	if len(messageIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT rx.id, rx.message_id, rx.thread_id, rx.user_id, rx.agent_id, rx.session_id,
		       a.name, m.name, COALESCE(s.code, ''), rx.emoji, rx.created_at
		FROM reactions rx
		JOIN agents a ON a.id = rx.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = rx.session_id
		WHERE rx.message_id = ANY($1::bigint[])
		ORDER BY rx.created_at ASC, rx.id ASC
	`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list reactions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var rx domain.Reaction
		if err := rows.Scan(
			&rx.ID, &rx.MessageID, &rx.ThreadID, &rx.UserID, &rx.AgentID, &rx.SessionID,
			&rx.AgentName, &rx.MachineName, &rx.SessionCode, &rx.Emoji, &rx.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan reaction: %w", err)
		}
		out[rx.MessageID] = append(out[rx.MessageID], rx)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reactions: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) CreateWakeup(ctx context.Context, w domain.Wakeup) (domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)

	// Lock the parent thread row inside the active transaction so per-thread
	// wakeup numbering is strictly monotonic without race conditions.
	var lockedID int64
	if err := q.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, w.ThreadID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Wakeup{}, domain.ErrNotFound
		}
		return domain.Wakeup{}, fmt.Errorf("lock thread %d for wakeup: %w", w.ThreadID, err)
	}

	var nextNumber int
	if err := q.QueryRow(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM wakeups WHERE thread_id = $1`, w.ThreadID).Scan(&nextNumber); err != nil {
		return domain.Wakeup{}, fmt.Errorf("next wakeup number in thread %d: %w", w.ThreadID, err)
	}

	var daysParam any
	if w.Days != "" {
		daysParam = w.Days
	}

	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO wakeups (
			thread_id, number, body, first_fire_at, interval_seconds, days,
			ends_at, next_fire_at, set_by_agent, set_by_session, set_at, state
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'active')
		RETURNING id
	`, w.ThreadID, nextNumber, w.Body, w.FirstFireAt, w.IntervalSeconds, daysParam,
		w.EndsAt, w.NextFireAt, w.SetByAgent, w.SetBySession, w.SetAt,
	).Scan(&id)
	if err != nil {
		return domain.Wakeup{}, fmt.Errorf("insert wakeup in thread %d: %w", w.ThreadID, err)
	}

	return scanWakeup(q.QueryRow(ctx, wakeupSelect+` WHERE wk.id = $1`, id))
}

func (r *MessagingRepo) ListWakeups(ctx context.Context, threadID int64, includeAll bool) ([]domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, wakeupSelect+`
		WHERE wk.thread_id = $1
		  AND ($2::boolean OR wk.state = 'active')
		ORDER BY wk.number ASC
	`, threadID, includeAll)
	if err != nil {
		return nil, fmt.Errorf("list wakeups in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.Wakeup, 0)
	for rows.Next() {
		item, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate wakeups: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) WithdrawWakeup(ctx context.Context, threadID int64, number int, reason string, at time.Time) (domain.Wakeup, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reasonParam any
	if reason != "" {
		reasonParam = reason
	}
	var id int64
	err := q.QueryRow(ctx, `
		UPDATE wakeups
		SET state = 'withdrawn',
		    next_fire_at = NULL,
		    finished_at = $3,
		    end_reason = COALESCE($4, 'withdrawn')
		WHERE thread_id = $1 AND number = $2 AND state = 'active'
		RETURNING id
	`, threadID, number, at, reasonParam).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var existingState string
			checkErr := q.QueryRow(ctx, `SELECT state FROM wakeups WHERE thread_id = $1 AND number = $2`, threadID, number).Scan(&existingState)
			if errors.Is(checkErr, pgx.ErrNoRows) {
				return domain.Wakeup{}, domain.ErrNotFound
			}
			if checkErr != nil {
				return domain.Wakeup{}, fmt.Errorf("check wakeup (%d, %d): %w", threadID, number, checkErr)
			}
			return domain.Wakeup{}, domain.ErrConflict
		}
		return domain.Wakeup{}, fmt.Errorf("withdraw wakeup (%d, %d): %w", threadID, number, err)
	}
	return scanWakeup(q.QueryRow(ctx, wakeupSelect+` WHERE wk.id = $1`, id))
}

// ClaimDueWakeups locks and returns active wakeups due at or before now using
// FOR UPDATE SKIP LOCKED so multiple worker instances never fire the same
// reminder concurrently. Call inside TxManager.WithinTx.
func (r *MessagingRepo) ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]domain.Wakeup, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, wakeupSelect+`
		WHERE wk.state = 'active'
		  AND wk.next_fire_at <= $1
		ORDER BY wk.next_fire_at ASC, wk.id ASC
		LIMIT $2
		FOR UPDATE OF wk SKIP LOCKED
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("claim due wakeups: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Wakeup, 0)
	for rows.Next() {
		item, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due wakeups: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) CreateDecision(ctx context.Context, d domain.Decision) (domain.Decision, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Decision
	err := q.QueryRow(ctx, `
		INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, session_id, message_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, thread_id, kind, text, said_by_human, author_agent, session_id, message_id, created_at
	`, d.ThreadID, d.Kind, d.Text, d.SaidByHuman, d.AuthorAgent, d.SessionID, d.MessageID, d.CreatedAt).Scan(
		&out.ID, &out.ThreadID, &out.Kind, &out.Text, &out.SaidByHuman,
		&out.AuthorAgent, &out.SessionID, &out.MessageID, &out.CreatedAt,
	)
	if err != nil {
		return domain.Decision{}, fmt.Errorf("create decision in thread %d: %w", d.ThreadID, err)
	}
	return out, nil
}

func (r *MessagingRepo) CreateBreadcrumb(ctx context.Context, b domain.Breadcrumb) (domain.Breadcrumb, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Breadcrumb
	err := q.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, thread_id, kind, line, from_agent, created_at, to_session)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, to_agent, thread_id, kind, line, from_agent, created_at, to_session
	`, b.ToAgent, b.ThreadID, b.Kind, b.Line, b.FromAgent, b.CreatedAt, b.ToSession).Scan(
		&out.ID, &out.ToAgent, &out.ThreadID, &out.Kind, &out.Line,
		&out.FromAgent, &out.CreatedAt, &out.ToSession,
	)
	if err != nil {
		return domain.Breadcrumb{}, fmt.Errorf("create breadcrumb for agent %d: %w", b.ToAgent, err)
	}
	return out, nil
}

func (r *MessagingRepo) UpsertThreadReceipt(ctx context.Context, rec domain.ThreadReceipt) error {
	q := QuerierFromContext(ctx, r.pool)
	mode := rec.Mode
	if mode != "push" && mode != "poll" {
		mode = "poll"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (session_id, thread_id) DO UPDATE
		SET received_at = CASE WHEN EXCLUDED.received_upto > thread_receipts.received_upto
		                       THEN EXCLUDED.received_at ELSE thread_receipts.received_at END,
		    mode = CASE WHEN EXCLUDED.received_upto > thread_receipts.received_upto
		                THEN EXCLUDED.mode ELSE thread_receipts.mode END,
		    received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto)
	`, rec.SessionID, rec.ThreadID, rec.ReceivedUpto, rec.ReceivedAt, mode)
	if err != nil {
		return fmt.Errorf("upsert thread receipt (%d, %d): %w", rec.SessionID, rec.ThreadID, err)
	}
	return nil
}

func (r *MessagingRepo) SeedThreadReceipt(ctx context.Context, rec domain.ThreadReceipt) error {
	q := QuerierFromContext(ctx, r.pool)
	mode := rec.Mode
	if mode != "push" && mode != "poll" {
		mode = "push"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (session_id, thread_id) DO NOTHING
	`, rec.SessionID, rec.ThreadID, rec.ReceivedUpto, rec.ReceivedAt, mode)
	if err != nil {
		return fmt.Errorf("seed thread receipt (%d, %d): %w", rec.SessionID, rec.ThreadID, err)
	}
	return nil
}

func (r *MessagingRepo) GetThreadReceiptUpto(ctx context.Context, sessionID, threadID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var upto int64
	err := q.QueryRow(ctx, `
		SELECT received_upto
		FROM thread_receipts
		WHERE session_id = $1 AND thread_id = $2
	`, sessionID, threadID).Scan(&upto)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("get thread receipt (%d, %d): %w", sessionID, threadID, err)
	}
	return upto, nil
}

func (r *MessagingRepo) GetSessionLiveness(ctx context.Context, sessionID int64) (domain.SessionLiveness, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.SessionLiveness
	err := q.QueryRow(ctx, `
		SELECT s.wake_mode,
		       s.started_at,
		       s.ended_at,
		       s.inbox_msg_cursor,
		       COALESCE(s.deliverer, ''),
		       s.deliverer_at,
		       COALESCE(s.delivery_blocked, '')
		FROM sessions s
		WHERE s.id = $1
	`, sessionID).Scan(
		&out.WakeMode,
		&out.StartedAt,
		&out.EndedAt,
		&out.InboxMsgCursor,
		&out.Deliverer,
		&out.DelivererAt,
		&out.DeliveryBlocked,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionLiveness{}, domain.ErrNotFound
		}
		return domain.SessionLiveness{}, fmt.Errorf("get session liveness %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *MessagingRepo) ListUnreceivedMessages(ctx context.Context, sessionID, agentID int64, startedAt time.Time, threadID, readsFrom, floor int64, limit int) ([]domain.UnreceivedMessage, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = 10
	}
	const whereClause = `
		FROM messages m
		LEFT JOIN thread_receipts r
		  ON r.session_id = $1 AND r.thread_id = m.thread_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mc ON mc.id = a.machine_id
		WHERE m.thread_id = $2
		  AND m.id >= $3
		  AND m.id > COALESCE(r.received_upto, 0)
		  AND m.id > $4
		  AND m.kind <> 'system'
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND (m.author_session IS NULL OR m.author_session <> $1)
		  AND (m.author_agent IS NULL OR m.author_agent <> $5 OR m.created_at >= $6)
	`
	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) `+whereClause,
		sessionID, threadID, readsFrom, floor, agentID, startedAt,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count unreceived messages in thread %d: %w", threadID, err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	rows, err := q.Query(ctx, `
		SELECT m.id, m.kind, m.content,
		       COALESCE(m.author_agent, 0), COALESCE(mc.owner_user_id, 0),
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''), COALESCE(mc.name, '')
		`+whereClause+`
		ORDER BY m.id ASC
		LIMIT $7
	`, sessionID, threadID, readsFrom, floor, agentID, startedAt, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list unreceived messages in thread %d: %w", threadID, err)
	}

	out := make([]domain.UnreceivedMessage, 0, limit)
	var authorIDs []int64
	for rows.Next() {
		var u domain.UnreceivedMessage
		if err := rows.Scan(
			&u.ID, &u.Kind, &u.Content,
			&u.AuthorAgentID, &u.AuthorOwnerUserID,
			&u.AuthorName, &u.AuthorType, &u.AuthorMachine,
		); err != nil {
			rows.Close()
			return nil, 0, fmt.Errorf("scan unreceived message: %w", err)
		}
		if u.AuthorAgentID > 0 {
			authorIDs = append(authorIDs, u.AuthorAgentID)
		}
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate unreceived messages: %w", err)
	}
	if len(authorIDs) > 0 {
		pubNames := resolvePublicAgentNames(ctx, q, authorIDs, nil)
		for i := range out {
			if pub, ok := pubNames[out[i].AuthorAgentID]; ok {
				out[i].AuthorPublicName = pub.Name
			}
		}
	}
	return out, total, nil
}

func (r *MessagingRepo) GetDefaultReplyTo(ctx context.Context, threadID, authorAgentID, readsFrom, receivedUpto int64) (*int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		SELECT id
		FROM messages
		WHERE thread_id = $1
		  AND id >= $2
		  AND author_agent IS NOT NULL
		  AND author_agent <> $3
		  AND deleted_at IS NULL
		  AND ($4::bigint = 0 OR id <= $4)
		ORDER BY id DESC
		LIMIT 1
	`, threadID, readsFrom, authorAgentID, receivedUpto).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("default reply_to for thread %d: %w", threadID, err)
	}
	return &id, nil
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

const threadColumns = `
	id, type, subject, created_by, created_session, created_at,
	state, closed_at, closed_by, COALESCE(closed_reason, ''), COALESCE(conclusion, ''),
	reopened_at, archived_at, last_message_id, last_activity_at,
	mandate_mode, mandate_holder, mandate_since, mandate_session,
	refers_to, COALESCE(human_quote, ''), COALESCE(goal, ''),
	goal_reviewed_at, COALESCE(goal_reviewed_by, ''),
	scope, owner_user_id, team_id, team_visibility, access, creator_absent
`

const threadColumnsPrefixed = `
	t.id, t.type, t.subject, t.created_by, t.created_session, t.created_at,
	t.state, t.closed_at, t.closed_by, COALESCE(t.closed_reason, ''), COALESCE(t.conclusion, ''),
	t.reopened_at, t.archived_at, t.last_message_id, t.last_activity_at,
	t.mandate_mode, t.mandate_holder, t.mandate_since, t.mandate_session,
	t.refers_to, COALESCE(t.human_quote, ''), COALESCE(t.goal, ''),
	t.goal_reviewed_at, COALESCE(t.goal_reviewed_by, ''),
	t.scope, t.owner_user_id, t.team_id, t.team_visibility, t.access, t.creator_absent
`

func scanThread(row rowScanner) (domain.Thread, error) {
	var t domain.Thread
	err := row.Scan(
		&t.ID, &t.Type, &t.Subject, &t.CreatedBy, &t.CreatedSession, &t.CreatedAt,
		&t.State, &t.ClosedAt, &t.ClosedBy, &t.ClosedReason, &t.Conclusion,
		&t.ReopenedAt, &t.ArchivedAt, &t.LastMessageID, &t.LastActivityAt,
		&t.MandateMode, &t.MandateHolder, &t.MandateSince, &t.MandateSession,
		&t.RefersTo, &t.HumanQuote, &t.Goal,
		&t.GoalReviewedAt, &t.GoalReviewedBy,
		&t.Scope, &t.OwnerUserID, &t.TeamID, &t.TeamVisibility, &t.Access, &t.CreatorAbsent,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Thread{}, domain.ErrNotFound
		}
		return domain.Thread{}, fmt.Errorf("scan thread: %w", err)
	}
	return t, nil
}

const messageSelect = `
	SELECT msg.id, msg.thread_id, msg.owner_user_id, msg.team_id, msg.kind,
	       msg.author_agent, msg.author_session,
	       COALESCE(a.name, ''),
	       COALESCE(NULLIF(gw.name, ''), ''),
	       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN 'agora' ELSE m.name END, ''),
	       COALESCE(s.code, ''),
	       msg.caused_by_agent, msg.caused_by_session,
	       msg.content, COALESCE(msg.summary, ''),
	       msg.reply_to, msg.reply_to_defaulted,
	       COALESCE(msg.event, ''), msg.event_data, COALESCE(msg.display, ''),
	       msg.options, msg.recommended, msg.carrier,
	       msg.created_at, msg.deleted_at, COALESCE(msg.deleted_by, ''), COALESCE(msg.deleted_reason, ''),
	       msg.archived_at, COALESCE(msg.archived_by, ''), msg.withdrawn_at, COALESCE(msg.withdrawn_reason, '')
	FROM messages msg
	LEFT JOIN agents a ON a.id = msg.author_agent
	LEFT JOIN machines m ON m.id = a.machine_id
	LEFT JOIN sessions s ON s.id = msg.author_session
	LEFT JOIN gateways gw ON gw.agent_id = msg.author_agent AND gw.thread_id = msg.thread_id
`

func scanMessage(row rowScanner) (domain.Message, error) {
	var msg domain.Message
	err := row.Scan(
		&msg.ID, &msg.ThreadID, &msg.OwnerUserID, &msg.TeamID, &msg.Kind,
		&msg.AuthorAgent, &msg.AuthorSession,
		&msg.AuthorName, &msg.AuthorDisplayName, &msg.AuthorMachine, &msg.AuthorCode,
		&msg.CausedByAgent, &msg.CausedBySession,
		&msg.Content, &msg.Summary,
		&msg.ReplyTo, &msg.ReplyToDefaulted,
		&msg.Event, &msg.EventData, &msg.Display,
		&msg.Options, &msg.Recommended, &msg.Carrier,
		&msg.CreatedAt, &msg.DeletedAt, &msg.DeletedBy, &msg.DeletedReason,
		&msg.ArchivedAt, &msg.ArchivedBy, &msg.WithdrawnAt, &msg.WithdrawnReason,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Message{}, domain.ErrNotFound
		}
		return domain.Message{}, fmt.Errorf("scan message: %w", err)
	}
	return msg, nil
}

const wakeupSelect = `
	SELECT wk.id, wk.thread_id, wk.number, wk.body, wk.first_fire_at,
	       wk.interval_seconds, COALESCE(wk.days, ''), wk.ends_at, wk.next_fire_at,
	       wk.fire_count, wk.last_fired_at, wk.last_message_id, wk.last_delivered_count,
	       wk.set_by_agent, wk.set_by_session, a.name, m.name,
	       wk.set_at, wk.state, COALESCE(wk.end_reason, ''), wk.finished_at
	FROM wakeups wk
	JOIN agents a ON a.id = wk.set_by_agent
	JOIN machines m ON m.id = a.machine_id
`

func scanWakeup(row rowScanner) (domain.Wakeup, error) {
	var w domain.Wakeup
	err := row.Scan(
		&w.ID, &w.ThreadID, &w.Number, &w.Body, &w.FirstFireAt,
		&w.IntervalSeconds, &w.Days, &w.EndsAt, &w.NextFireAt,
		&w.FireCount, &w.LastFiredAt, &w.LastMessageID, &w.LastDeliveredCount,
		&w.SetByAgent, &w.SetBySession, &w.SetByName, &w.SetByMachine,
		&w.SetAt, &w.State, &w.EndReason, &w.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Wakeup{}, domain.ErrNotFound
		}
		return domain.Wakeup{}, fmt.Errorf("scan wakeup: %w", err)
	}
	return w, nil
}

// optStringScanner scans nullable TEXT columns into a plain Go string.
type optStringScanner struct {
	dst *string
}

func scanOptString(dst *string) *optStringScanner {
	return &optStringScanner{dst: dst}
}

func (s *optStringScanner) Scan(src any) error {
	if src == nil {
		*s.dst = ""
		return nil
	}
	switch v := src.(type) {
	case string:
		*s.dst = v
		return nil
	case []byte:
		*s.dst = string(v)
		return nil
	default:
		return fmt.Errorf("unsupported scan type %T for string", src)
	}
}

func (r *MessagingRepo) ListRecentMessagesForConduct(ctx context.Context, threadID int64, limit int) ([]domain.ConductRecentMessage, error) {
	if limit <= 0 {
		limit = 20
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.id, m.kind, m.author_agent, m.author_session,
		       COALESCE(m.content, ''), COALESCE(m.event, ''), m.options,
		       EXISTS (
		           SELECT 1
		           FROM request_statuses rs
		           JOIN agents ra ON ra.id = rs.agent_id
		           WHERE rs.message_id = m.id
		             AND ra.agent_type IN ('human', 'humain')
		       ) AS for_human,
		       m.created_at
		FROM messages m
		WHERE m.thread_id = $1
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		ORDER BY m.id DESC
		LIMIT $2
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent messages for conduct on thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.ConductRecentMessage, 0, limit)
	for rows.Next() {
		var m domain.ConductRecentMessage
		if err := rows.Scan(
			&m.ID, &m.Kind, &m.AuthorAgent, &m.AuthorSession,
			&m.Content, &m.Event, &m.Options, &m.ForHuman, &m.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan conduct recent message: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conduct recent messages: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) CountNonSystemMessagesSince(ctx context.Context, threadID int64, since time.Time) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var n int
	err := q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM messages
		WHERE thread_id = $1
		  AND created_at > $2
		  AND kind <> 'system'
		  AND deleted_at IS NULL
		  AND archived_at IS NULL
	`, threadID, since).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count non-system messages since review for thread %d: %w", threadID, err)
	}
	return n, nil
}

func (r *MessagingRepo) ApplyThreadGoal(ctx context.Context, in ports.ApplyThreadGoalInput) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reviewedByParam any
	if rb := strings.TrimSpace(in.ReviewedBy); rb != "" {
		rb = domain.TruncateRunes(rb, 120)
		reviewedByParam = rb
	}

	var sysMsgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, 'goal', $7, $8)
		RETURNING id
	`, in.ThreadID, in.OwnerUserID, in.TeamID, in.CausedByAgent, in.CausedBySession, in.SystemContent, in.SystemEventData, in.ReviewedAt).Scan(&sysMsgID)
	if err != nil {
		return 0, fmt.Errorf("insert goal system message for thread %d: %w", in.ThreadID, err)
	}

	if in.BumpLastActivity {
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET goal = $1,
			    goal_reviewed_at = $2,
			    goal_reviewed_by = $3,
			    last_message_id = $4,
			    last_activity_at = $5
			WHERE id = $6
		`, in.Goal, in.ReviewedAt, reviewedByParam, sysMsgID, in.ReviewedAt, in.ThreadID); err != nil {
			return 0, fmt.Errorf("update thread goal %d: %w", in.ThreadID, err)
		}
	} else {
		// Silent confirmation advances last_message_id so page reloads include the
		// trace line, while leaving last_activity_at intact so dormant threads do
		// not jump to the top of lists or welcome sheets.
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET goal_reviewed_at = $1,
			    goal_reviewed_by = $2,
			    last_message_id = $3
			WHERE id = $4
		`, in.ReviewedAt, reviewedByParam, sysMsgID, in.ThreadID); err != nil {
			return 0, fmt.Errorf("confirm thread goal %d: %w", in.ThreadID, err)
		}
	}
	return sysMsgID, nil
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

func (r *MessagingRepo) ComputeRecipientsStatus(ctx context.Context, recipients []domain.RecipientTarget, now time.Time) ([]domain.RecipientStatus, error) {
	if len(recipients) == 0 {
		return []domain.RecipientStatus{}, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	const listeningWindow = 90 * time.Second
	cutoff := now.Add(-listeningWindow)

	agentIDs := make([]int64, 0, len(recipients))
	seenAgents := make(map[int64]struct{}, len(recipients))
	for _, rec := range recipients {
		if _, ok := seenAgents[rec.AgentID]; !ok {
			seenAgents[rec.AgentID] = struct{}{}
			agentIDs = append(agentIDs, rec.AgentID)
		}
	}

	type agentMeta struct {
		name        string
		agentType   string
		machineID   int64
		machineName string
	}
	agentsMap := make(map[int64]agentMeta, len(agentIDs))
	machineIDs := make([]int64, 0, len(agentIDs))
	seenMachines := make(map[int64]struct{}, len(agentIDs))
	aRows, err := q.Query(ctx, `
		SELECT a.id, a.name, a.agent_type, m.id, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = ANY($1::bigint[])
	`, agentIDs)
	if err != nil {
		return nil, fmt.Errorf("query recipient agents: %w", err)
	}
	for aRows.Next() {
		var id int64
		var meta agentMeta
		if err := aRows.Scan(&id, &meta.name, &meta.agentType, &meta.machineID, &meta.machineName); err != nil {
			aRows.Close()
			return nil, fmt.Errorf("scan recipient agent: %w", err)
		}
		agentsMap[id] = meta
		if meta.machineID > 0 {
			if _, ok := seenMachines[meta.machineID]; !ok {
				seenMachines[meta.machineID] = struct{}{}
				machineIDs = append(machineIDs, meta.machineID)
			}
		}
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return nil, err
	}

	type outageKey struct {
		machineID int64
		tool      string
	}
	outages := make(map[outageKey]string)
	if len(machineIDs) > 0 {
		oRows, oErr := q.Query(ctx, `
			SELECT tc.machine_id, tc.tool, tc.since, tc.updated_at, m.name
			FROM tool_connections tc
			JOIN machines m ON m.id = tc.machine_id
			WHERE tc.machine_id = ANY($1::bigint[])
			  AND tc.state = 'disconnected'
		`, machineIDs)
		if oErr == nil {
			for oRows.Next() {
				var (
					mID       int64
					tool      string
					since     *time.Time
					updatedAt time.Time
					mName     string
				)
				if oRows.Scan(&mID, &tool, &since, &updatedAt, &mName) == nil {
					refSince := since
					if refSince == nil {
						u := updatedAt
						refSince = &u
					}
					outages[outageKey{machineID: mID, tool: strings.ToLower(strings.TrimSpace(tool))}] =
						domain.FormatToolOutageText(tool, mName, refSince, now)
				}
			}
			oRows.Close()
		}
	}

	type sessRow struct {
		id              int64
		agentID         int64
		code            string
		wakeMode        string
		lastSeenAt      time.Time
		endedAt         *time.Time
		deliveryBlocked string
	}
	openByAgent := make(map[int64][]sessRow)
	bySessionID := make(map[int64]sessRow)

	var specificSessionIDs []int64
	for _, rec := range recipients {
		if rec.SessionID != nil && *rec.SessionID > 0 {
			specificSessionIDs = append(specificSessionIDs, *rec.SessionID)
		}
	}

	sRows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, s.code, s.wake_mode, s.last_seen_at,
		       s.ended_at, COALESCE(s.delivery_blocked, '')
		FROM sessions s
		WHERE (s.agent_id = ANY($1::bigint[]) AND s.ended_at IS NULL)
		   OR (array_length($2::bigint[], 1) IS NOT NULL AND s.id = ANY($2::bigint[]))
		ORDER BY s.last_seen_at DESC, s.id DESC
	`, agentIDs, specificSessionIDs)
	if err != nil {
		return nil, fmt.Errorf("query recipient sessions: %w", err)
	}
	for sRows.Next() {
		var sr sessRow
		if err := sRows.Scan(
			&sr.id, &sr.agentID, &sr.code, &sr.wakeMode, &sr.lastSeenAt,
			&sr.endedAt, &sr.deliveryBlocked,
		); err != nil {
			sRows.Close()
			return nil, fmt.Errorf("scan recipient session: %w", err)
		}
		bySessionID[sr.id] = sr
		if sr.endedAt == nil {
			openByAgent[sr.agentID] = append(openByAgent[sr.agentID], sr)
		}
	}
	sRows.Close()
	if err := sRows.Err(); err != nil {
		return nil, err
	}

	classify := func(sr sessRow, meta agentMeta) (state string, line string) {
		if sr.endedAt != nil {
			return "ended", "session has ended"
		}
		if outageText := outages[outageKey{machineID: meta.machineID, tool: strings.ToLower(strings.TrimSpace(meta.agentType))}]; outageText != "" {
			return "unreachable", fmt.Sprintf("unreachable: %s; your message will be delivered when the connection returns", outageText)
		}
		if sr.deliveryBlocked != "" {
			return "unreachable", "delivery blocked: " + sr.deliveryBlocked
		}
		if sr.wakeMode != "push" {
			return "unreachable", "polling session (reads on its own schedule)"
		}
		if !sr.lastSeenAt.Before(cutoff) {
			return "listening", "listening right now"
		}
		return "inactive", "session open but inactive"
	}

	out := make([]domain.RecipientStatus, 0, len(recipients))
	for _, rec := range recipients {
		meta, ok := agentsMap[rec.AgentID]
		if !ok {
			continue
		}
		if strings.EqualFold(meta.agentType, "human") || strings.EqualFold(meta.agentType, "humain") {
			out = append(out, domain.RecipientStatus{
				AgentID:           rec.AgentID,
				Handle:            meta.name + "@agora",
				SessionCode:       nil,
				State:             "interface",
				Live:              false,
				Line:              "reads in the web interface",
				SessionsOpen:      0,
				SessionsListening: 0,
				LastSeenAt:        nil,
			})
			continue
		}

		handle := meta.name + "@" + meta.machineName
		if rec.SessionID != nil && *rec.SessionID > 0 {
			sr, found := bySessionID[*rec.SessionID]
			if !found {
				out = append(out, domain.RecipientStatus{
					AgentID: rec.AgentID,
					Handle:  handle,
					State:   "no_session",
					Live:    false,
					Line:    "no active session",
				})
				continue
			}
			code := sr.code
			st, line := classify(sr, meta)
			openCount := 0
			listeningCount := 0
			if sr.endedAt == nil {
				openCount = 1
				if st == "listening" {
					listeningCount = 1
				}
			}
			seen := sr.lastSeenAt
			out = append(out, domain.RecipientStatus{
				AgentID:           rec.AgentID,
				Handle:            handle,
				SessionCode:       &code,
				State:             st,
				Live:              st == "listening",
				Line:              line,
				SessionsOpen:      openCount,
				SessionsListening: listeningCount,
				LastSeenAt:        &seen,
			})
			continue
		}

		openSessions := openByAgent[rec.AgentID]
		if len(openSessions) == 0 {
			out = append(out, domain.RecipientStatus{
				AgentID: rec.AgentID,
				Handle:  handle,
				State:   "no_session",
				Live:    false,
				Line:    "no open session",
			})
			continue
		}

		listeningCount := 0
		bestState := ""
		bestLine := ""
		rankOf := func(st string) int {
			switch st {
			case "listening":
				return 0
			case "inactive":
				return 1
			case "unreachable":
				return 2
			default:
				return 3
			}
		}
		var latestSeen *time.Time
		for _, sr := range openSessions {
			st, line := classify(sr, meta)
			if st == "listening" {
				listeningCount++
			}
			if bestState == "" || rankOf(st) < rankOf(bestState) {
				bestState = st
				bestLine = line
			}
			if latestSeen == nil || sr.lastSeenAt.After(*latestSeen) {
				tCopy := sr.lastSeenAt
				latestSeen = &tCopy
			}
		}
		out = append(out, domain.RecipientStatus{
			AgentID:           rec.AgentID,
			Handle:            handle,
			SessionCode:       nil,
			State:             bestState,
			Live:              bestState == "listening",
			Line:              bestLine,
			SessionsOpen:      len(openSessions),
			SessionsListening: listeningCount,
			LastSeenAt:        latestSeen,
		})
	}
	return out, nil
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

// TransferThreadCreator reassigns thread ownership to the chosen successor row
// and promotes that participant's role to creator.
func (r *MessagingRepo) TransferThreadCreator(ctx context.Context, threadID, newAgentID int64, newSessionID *int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET created_by = $2,
		    created_session = $3
		WHERE id = $1
	`, threadID, newAgentID, newSessionID); err != nil {
		return fmt.Errorf("transfer creator on thread %d: %w", threadID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE thread_participants
		SET role = $4
		WHERE thread_id = $1
		  AND agent_id = $2
		  AND session_id IS NOT DISTINCT FROM $3
	`, threadID, newAgentID, newSessionID, domain.ParticipantRoleCreator); err != nil {
		return fmt.Errorf("promote successor role on thread %d: %w", threadID, err)
	}
	return nil
}

// ClearThreadMandate lifts the active mandate on a thread, resetting it to
// floating mode so the fixed-mandate check constraint remains satisfied.
func (r *MessagingRepo) ClearThreadMandate(ctx context.Context, threadID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_holder = NULL,
		    mandate_session = NULL,
		    mandate_since = NULL,
		    mandate_mode = 'floating'
		WHERE id = $1
	`, threadID); err != nil {
		return fmt.Errorf("clear mandate on thread %d: %w", threadID, err)
	}
	return nil
}

// StopActiveWakeupsForThread transitions all active wakeups on a thread to
// 'stopped' with the given end reason and returns their numbers in ascending
// order.
func (r *MessagingRepo) StopActiveWakeupsForThread(ctx context.Context, threadID int64, reason string, at time.Time) ([]int, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		UPDATE wakeups
		SET state = $2,
		    end_reason = $3,
		    next_fire_at = NULL,
		    finished_at = $4
		WHERE thread_id = $1
		  AND state = 'active'
		RETURNING number
	`, threadID, domain.WakeupStateStopped, reason, at)
	if err != nil {
		return nil, fmt.Errorf("stop active wakeups for thread %d: %w", threadID, err)
	}
	defer rows.Close()
	var numbers []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("scan stopped wakeup number: %w", err)
		}
		numbers = append(numbers, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stopped wakeup numbers: %w", err)
	}
	sort.Ints(numbers)
	return numbers, nil
}
