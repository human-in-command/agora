package postgres

// ContentRepo core: struct, constructor, interface checks, thread scope and
// membership queries, and agent identity helpers (see content_repo_threads.go for
// message appends and session chains).

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// ContentRepo implements ports.ContentRepository backed by PostgreSQL.
type ContentRepo struct {
	pool *pgxpool.Pool
}

var _ ports.ContentRepository = (*ContentRepo)(nil)

// NewContentRepo creates a ContentRepo bound to pool.
func NewContentRepo(pool *pgxpool.Pool) *ContentRepo {
	return &ContentRepo{pool: pool}
}

func (r *ContentRepo) GetThreadSummary(ctx context.Context, threadID int64) (domain.ThreadSummary, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.ThreadSummary
	err := q.QueryRow(ctx, `
		SELECT id, subject, state, scope, COALESCE(access, 'free'), COALESCE(team_visibility, 'team'),
		       owner_user_id, team_id, created_by, last_message_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(
		&out.ID, &out.Subject, &out.State, &out.Scope, &out.Access, &out.TeamVisibility,
		&out.OwnerUserID, &out.TeamID, &out.CreatedBy, &out.LastMessageID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadSummary{}, domain.ErrNotFound
		}
		return domain.ThreadSummary{}, fmt.Errorf("get thread summary %d: %w", threadID, err)
	}
	return out, nil
}

func (r *ContentRepo) HasSessionTeamThreadScope(ctx context.Context, threadID, teamID, agentID int64, sessionID *int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ok bool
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
			  AND $3::bigint IS NOT NULL
			  AND $3::bigint > 0
			  AND av.liaison_session_id = $3
		) OR EXISTS (
			SELECT 1
			FROM thread_agent_grants g
			JOIN threads t ON t.id = g.thread_id
			WHERE g.thread_id = $4
			  AND g.agent_id = $1
			  AND g.revoked_at IS NULL
			  AND t.state = 'open'
		)
	`, agentID, teamID, sessionID, threadID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check session team thread scope (%d, %d): %w", threadID, agentID, err)
	}
	return ok, nil
}

func (r *ContentRepo) IsAgentParticipantInAnyThread(ctx context.Context, agentID int64, threadIDs []int64) (bool, error) {
	if agentID <= 0 || len(threadIDs) == 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM thread_participants
			WHERE agent_id = $1 AND thread_id = ANY($2::bigint[])
		)
	`, agentID, threadIDs).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check agent %d participant in threads: %w", agentID, err)
	}
	return exists, nil
}

func (r *ContentRepo) IsThreadParticipant(ctx context.Context, threadID, agentID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
		)
	`, threadID, agentID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check thread participant (%d, %d): %w", threadID, agentID, err)
	}
	return exists, nil
}

func (r *ContentRepo) IsUserThreadMember(ctx context.Context, threadID, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM threads t
			WHERE t.id = $1
			  AND (
				  (t.scope = 'personal' AND t.owner_user_id = $2)
				  OR (
					  t.scope = 'team'
					  AND t.team_id IS NOT NULL
					  AND (
						  (
							  COALESCE(t.team_visibility, 'team') = 'team'
							  AND EXISTS (
								  SELECT 1 FROM team_members tm
								  JOIN teams team ON team.id = tm.team_id
								  LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
								  WHERE tm.team_id = t.team_id
								    AND tm.user_id = $2
								    AND COALESCE(mb.role, 'member') <> 'guest'
							  )
						  )
						  OR EXISTS (
							  SELECT 1 FROM thread_participants tp
							  JOIN agents a ON a.id = tp.agent_id
							  JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $2
							  WHERE tp.thread_id = t.id
							    AND a.user_id = $2
							    AND a.agent_type IN ('human', 'humain')
						  )
						  OR EXISTS (
							  SELECT 1 FROM thread_participants tp
							  JOIN agents a ON a.id = tp.agent_id
							  JOIN machines m ON m.id = a.machine_id
							  JOIN availabilities av ON av.agent_id = a.id
							    AND av.team_id = t.team_id
							    AND av.liaison_session_id = tp.session_id
							    AND av.revoked_at IS NULL
							    AND (av.expires_at IS NULL OR av.expires_at > now())
							  JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = m.owner_user_id
							  JOIN teams team ON team.id = tm.team_id
							  LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
							  WHERE tp.thread_id = t.id
							    AND tp.session_id IS NOT NULL
							    AND a.agent_type NOT IN ('human', 'humain')
							    AND m.owner_user_id = $2
							    AND COALESCE(mb.role, 'member') <> 'guest'
						  )
					  )
				  )
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check thread user member (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *ContentRepo) GetAgentOwnerUserID(ctx context.Context, agentID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerUserID int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(m.owner_user_id, 0)
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, agentID).Scan(&ownerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get agent %d owner_user_id: %w", agentID, err)
	}
	return ownerUserID, nil
}

func (r *ContentRepo) EnsureHumanAgent(ctx context.Context, userID int64, login string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var agentID int64
	err := q.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id LIMIT 1
	`, userID).Scan(&agentID)
	if err == nil {
		return agentID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("lookup human agent for user %d: %w", userID, err)
	}

	machineID, err := r.ensureVirtualMachine(ctx, userID, "agora", true, now)
	if err != nil {
		return 0, err
	}
	name := login
	if len(name) < 2 {
		name = fmt.Sprintf("user-%d", userID)
	}
	name = domain.TruncateRunes(name, 63)

	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
		ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id
	`, machineID, name, userID, now).Scan(&agentID)
	if err != nil {
		return 0, fmt.Errorf("ensure human agent for user %d: %w", userID, err)
	}
	return agentID, nil
}

func (r *ContentRepo) EnsureGuestAgent(ctx context.Context, ownerUserID int64, uniqueName string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	machineID, err := r.ensureVirtualMachine(ctx, ownerUserID, "gateway", false, now)
	if err != nil {
		return 0, err
	}
	if len(uniqueName) < 2 {
		uniqueName = "guest-user"
	}
	uniqueName = domain.TruncateRunes(uniqueName, 63)
	var agentID int64
	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'guest', $2, 'gateway', NULL, $3, $3)
		RETURNING id
	`, machineID, uniqueName, now).Scan(&agentID)
	if err != nil {
		return 0, fmt.Errorf("create guest agent %q: %w", uniqueName, err)
	}
	return agentID, nil
}

func (r *ContentRepo) ensureVirtualMachine(ctx context.Context, ownerUserID int64, name string, isInterface bool, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2
	`, ownerUserID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("lookup virtual machine %q: %w", name, err)
	}
	err = q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, $2, 'application', FALSE, $3, $4)
		ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = machines.is_interface OR EXCLUDED.is_interface
		RETURNING id
	`, ownerUserID, name, isInterface, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create virtual machine %q: %w", name, err)
	}
	return id, nil
}

func (r *ContentRepo) AddThreadParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64, role string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if role == "" {
		role = "member"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, threadID, agentID, sessionID, role, now)
	if err != nil {
		return fmt.Errorf("add thread participant (%d, %d): %w", threadID, agentID, err)
	}
	return nil
}

func (r *ContentRepo) ListActiveParticipantSessionIDs(ctx context.Context, threadID int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT s.id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents a ON a.id = tp.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		JOIN sessions s ON s.agent_id = tp.agent_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		WHERE tp.thread_id = $1
		  AND s.ended_at IS NULL
		  AND (tp.session_id IS NULL OR tp.session_id = s.id)
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND COALESCE(sd.deliverer, s.deliverer) IN ('connector', 'connecteur')
		  AND (
		      (t.scope = 'personal' AND (t.owner_user_id IS NULL OR t.owner_user_id = COALESCE(a.user_id, m.owner_user_id)))
		      OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
		          EXISTS (
		              SELECT 1
		              FROM availabilities av
		              JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		              JOIN teams team ON team.id = tm.team_id
		              LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		              WHERE av.agent_id = a.id
		                AND av.team_id = t.team_id
		                AND av.liaison_session_id = s.id
		                AND av.revoked_at IS NULL
		                AND (av.expires_at IS NULL OR av.expires_at > now())
		                AND COALESCE(mb.role, 'member') <> 'guest'
		          )
		          OR EXISTS (
		              SELECT 1 FROM thread_agent_grants g
		              WHERE g.thread_id = t.id AND g.agent_id = a.id AND g.revoked_at IS NULL
		          )
		      ))
		  )
		ORDER BY s.id
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list active participant sessions for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan participant session id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
