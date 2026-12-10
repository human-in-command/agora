package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var (
	_ ports.ThreadZDRRepository       = (*OrchestrationRepo)(nil)
	_ ports.ThreadZDRRepository       = (*MessagingRepo)(nil)
	_ ports.ThreadZDRRepository       = (*SessionRepo)(nil)
	_ ports.ThreadZDRNoticeRepository = (*WorkerRepo)(nil)
)

// LoadThreadZDR implements ports.ThreadZDRRepository.
func (r *OrchestrationRepo) LoadThreadZDR(ctx context.Context, ownerUserID int64, scope ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return loadThreadZDR(ctx, r.pool, ownerUserID, scope)
}

// LoadThreadZDR implements ports.ThreadZDRRepository.
func (r *MessagingRepo) LoadThreadZDR(ctx context.Context, ownerUserID int64, scope ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return loadThreadZDR(ctx, r.pool, ownerUserID, scope)
}

// LoadThreadZDR implements ports.ThreadZDRRepository.
func (r *SessionRepo) LoadThreadZDR(ctx context.Context, ownerUserID int64, scope ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return loadThreadZDR(ctx, r.pool, ownerUserID, scope)
}

// LoadThreadZDR implements ports.ThreadZDRRepository.
func (r *WorkerRepo) LoadThreadZDR(ctx context.Context, ownerUserID int64, scope ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	return loadThreadZDR(ctx, r.pool, ownerUserID, scope)
}

// ListClientZDROwners implements ports.ThreadZDRNoticeRepository.
func (r *WorkerRepo) ListClientZDROwners(ctx context.Context) ([]int64, error) {
	var out []int64
	err := eachRow(ctx, QuerierFromContext(ctx, r.pool), func(rows pgx.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		out = append(out, id)
		return nil
	}, `SELECT DISTINCT owner_user_id FROM repositories WHERE client_zdr ORDER BY owner_user_id`)
	if err != nil {
		return nil, fmt.Errorf("list owners with a client project: %w", err)
	}
	return out, nil
}

// ListThreadZDRNotices implements ports.ThreadZDRNoticeRepository.
func (r *WorkerRepo) ListThreadZDRNotices(ctx context.Context, threadIDs []int64) ([]domain.ThreadZDRNotice, error) {
	var out []domain.ThreadZDRNotice
	err := eachRow(ctx, QuerierFromContext(ctx, r.pool), func(rows pgx.Rows) error {
		var n domain.ThreadZDRNotice
		if err := rows.Scan(&n.ThreadID, &n.Subscription, &n.Client); err != nil {
			return err
		}
		out = append(out, n)
		return nil
	}, `
		SELECT thread_id, COALESCE(event_data->>'subscription', ''), COALESCE(event_data->>'client', '') = 'true'
		FROM messages
		WHERE thread_id = ANY($1::bigint[])
		  AND kind = 'system'
		  AND event = 'invited'
		  AND event_data->>'by' = $2`, threadIDs, domain.ThreadZDREvent)
	if err != nil {
		return nil, fmt.Errorf("list ZDR lines of threads: %w", err)
	}
	return out, nil
}

func loadThreadZDR(ctx context.Context, pool *pgxpool.Pool, ownerUserID int64, scope ports.ThreadZDRScope) (*domain.ThreadZDR, error) {
	q := QuerierFromContext(ctx, pool)
	var client bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM repositories WHERE owner_user_id = $1 AND client_zdr)
	`, ownerUserID).Scan(&client); err != nil {
		return nil, fmt.Errorf("look for client projects of owner %d: %w", ownerUserID, err)
	}
	if !client {
		return nil, nil
	}
	index, err := loadMarkedProjects(ctx, q, ownerUserID)
	if err != nil {
		return nil, err
	}

	z := &domain.ThreadZDR{}
	if err := eachRow(ctx, q, func(rows pgx.Rows) error {
		var (
			s                  domain.ThreadSession
			in                 domain.SessionProjectInput
			adapter, agentType string
		)
		if err := rows.Scan(&s.ThreadID, &s.SessionID, &s.AgentID, &s.MachineID, &s.Name, &adapter, &agentType, &s.Model,
			&in.RepositoryID, &in.Remote, &in.RepoRoot, &in.CWD, &in.AgentRepo); err != nil {
			return err
		}
		in.MachineID = s.MachineID
		s.Tool = domain.SessionTool(adapter, agentType)
		project, ok := index.Resolve(in)
		s.ClientZDR = ok && project.ClientZDR
		z.Sessions = append(z.Sessions, s)
		return nil
	}, `
		SELECT t.id, s.id, a.id, a.machine_id, COALESCE(NULLIF(s.role, ''), '#' || s.code),
		       COALESCE(s.adapter, ''), COALESCE(a.agent_type, ''), COALESCE(s.model, ''),
		       s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''),
		       COALESCE(s.cwd, ''), COALESCE(a.repo, '')
		FROM threads t
		JOIN LATERAL (
		    SELECT DISTINCT s2.id
		    FROM thread_participants tp
		    JOIN sessions s2 ON s2.agent_id = tp.agent_id
		                    AND (tp.session_id IS NULL OR tp.session_id = s2.id)
		    WHERE tp.thread_id = t.id AND s2.ended_at IS NULL
		) member ON TRUE
		JOIN sessions s ON s.id = member.id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE t.owner_user_id = $1
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		  AND COALESCE(a.user_id, m.owner_user_id) = $1
		  AND a.agent_type NOT IN ('human', 'humain', 'guest', 'invite')
		  AND ($2::bigint = 0 OR t.id = $2)
		  AND ($3::bigint = 0 OR EXISTS (
		      SELECT 1
		      FROM sessions mine
		      JOIN thread_participants tp ON tp.agent_id = mine.agent_id
		                                 AND (tp.session_id IS NULL OR tp.session_id = mine.id)
		      WHERE mine.id = $3 AND tp.thread_id = t.id))
		ORDER BY t.id, s.id`, ownerUserID, scope.ThreadID, scope.SessionID); err != nil {
		return nil, fmt.Errorf("list sessions in the threads of owner %d: %w", ownerUserID, err)
	}

	orchestration := NewOrchestrationRepo(pool)
	if z.Accounts, err = orchestration.ListToolAccountsByOwner(ctx, ownerUserID); err != nil {
		return nil, err
	}
	if z.Installations, err = orchestration.ListInstallationsByOwner(ctx, ownerUserID); err != nil {
		return nil, err
	}
	return z, nil
}
