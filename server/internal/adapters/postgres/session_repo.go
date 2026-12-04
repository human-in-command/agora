package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// SessionRepo implements ports.SessionRepository backed by PostgreSQL.
type SessionRepo struct {
	pool *pgxpool.Pool
}

var _ ports.SessionRepository = (*SessionRepo)(nil)

// NewSessionRepo creates a SessionRepo bound to pool.
func NewSessionRepo(pool *pgxpool.Pool) *SessionRepo {
	return &SessionRepo{pool: pool}
}

func (r *SessionRepo) GetOrCreateAgent(ctx context.Context, machineID int64, agentType, name, repo string, now time.Time) (domain.Agent, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Agent
	err := q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		ON CONFLICT (machine_id, name) DO UPDATE
		SET agent_type = EXCLUDED.agent_type,
		    repo = EXCLUDED.repo,
		    last_seen_at = EXCLUDED.last_seen_at
		RETURNING id, machine_id, agent_type, name, repo, user_id, created_at, last_seen_at
	`, machineID, agentType, name, repo, now).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt,
	)
	if err != nil {
		return domain.Agent{}, fmt.Errorf("upsert agent %q on machine %d: %w", name, machineID, err)
	}
	return out, nil
}

func (r *SessionRepo) CreateSession(ctx context.Context, s domain.Session) (domain.Session, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		roleParam   any
		keyParam    any
		cwdParam    any
		remoteParam any
		rootParam   any
	)
	if s.Role != "" {
		roleParam = s.Role
	}
	if s.SessionKey != "" {
		keyParam = s.SessionKey
	}
	if s.CWD != "" {
		cwdParam = s.CWD
	}
	if s.RepoRemote != "" {
		remoteParam = s.RepoRemote
	}
	if s.RepoRoot != "" {
		rootParam = s.RepoRoot
	}
	wakeMode := s.WakeMode
	if wakeMode != "push" && wakeMode != "poll" {
		wakeMode = "poll"
	}

	var (
		out      domain.Session
		role     *string
		sessKey  *string
		endRsn   *string
		cwd      *string
		remote   *string
		repoRoot *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, session_key, adapter, wake_mode,
			started_at, last_seen_at, inbox_msg_cursor, inbox_bc_cursor,
			pid, cwd, repo_remote, repo_root
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7, $7,
			COALESCE((SELECT max(id) FROM messages), 0),
			COALESCE((SELECT max(id) FROM breadcrumbs), 0),
			$8, $9, $10, $11
		)
		RETURNING id, agent_id, code, role, session_key, adapter, wake_mode,
		          started_at, last_seen_at, ended_at, end_reason, relaunch_state,
		          pid, cwd, repo_remote, repo_root
	`, s.AgentID, s.Code, roleParam, keyParam, s.Adapter, wakeMode,
		s.StartedAt, s.PID, cwdParam, remoteParam, rootParam).Scan(
		&out.ID, &out.AgentID, &out.Code, &role, &sessKey, &out.Adapter, &out.WakeMode,
		&out.StartedAt, &out.LastSeenAt, &out.EndedAt, &endRsn, &out.RelaunchState,
		&out.PID, &cwd, &remote, &repoRoot,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Session{}, fmt.Errorf("create session: %w", domain.ErrConflict)
		}
		return domain.Session{}, fmt.Errorf("create session: %w", err)
	}
	fillSessionOptionals(&out, role, sessKey, endRsn, cwd, remote, repoRoot)
	return out, nil
}

func (r *SessionRepo) GetSessionByID(ctx context.Context, id int64) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanSessionDetail(q.QueryRow(ctx, sessionDetailSelect+` WHERE s.id = $1`, id))
}

func (r *SessionRepo) GetSessionByCode(ctx context.Context, code string) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanSessionDetail(q.QueryRow(ctx, sessionDetailSelect+` WHERE lower(s.code) = lower($1)`, code))
}

func (r *SessionRepo) FindActiveSessionByKey(ctx context.Context, machineID int64, sessionKey string) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanSessionDetail(q.QueryRow(ctx, sessionDetailSelect+`
		WHERE a.machine_id = $1 AND s.session_key = $2 AND s.ended_at IS NULL
		ORDER BY s.started_at DESC
		LIMIT 1
	`, machineID, sessionKey))
}

func (r *SessionRepo) TouchSession(ctx context.Context, id int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, id, now)
	if err != nil {
		return fmt.Errorf("touch session %d: %w", id, err)
	}
	return nil
}

func (r *SessionRepo) ListActiveSessions(ctx context.Context, filter domain.SessionFilter) ([]domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := q.Query(ctx, sessionDetailSelect+`
		WHERE s.ended_at IS NULL
		  AND ($1::bigint = 0 OR a.machine_id = $1)
		  AND ($2::bigint = 0 OR m.owner_user_id = $2)
		ORDER BY s.started_at DESC
		LIMIT $3
	`, filter.MachineID, filter.OwnerUserID, limit)
	if err != nil {
		return nil, fmt.Errorf("list active sessions: %w", err)
	}
	defer rows.Close()

	out := make([]domain.SessionDetail, 0)
	for rows.Next() {
		item, err := scanSessionDetail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active sessions: %w", err)
	}
	return out, nil
}

func (r *SessionRepo) CloseSession(ctx context.Context, sessionID int64, reason string, now time.Time) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	if reason != "restarted" && reason != "detached" && reason != "expired" && reason != "token_revoked" {
		reason = "detached"
	}
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET ended_at = COALESCE(ended_at, $2),
		    end_reason = COALESCE(end_reason, $3),
		    deliverer = NULL,
		    deliverer_at = NULL,
		    last_seen_at = $2
		WHERE id = $1
	`, sessionID, now, reason)
	if err != nil {
		return domain.SessionDetail{}, fmt.Errorf("close session %d: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.SessionDetail{}, domain.ErrNotFound
	}
	_, _ = q.Exec(ctx, `DELETE FROM session_deliverers WHERE session_id = $1`, sessionID)
	return r.GetSessionByID(ctx, sessionID)
}

func (r *SessionRepo) PatchSession(ctx context.Context, sessionID int64, role *string, clearRole bool, pushPaused *bool, now time.Time) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	if clearRole {
		if _, err := q.Exec(ctx, `UPDATE sessions SET role = NULL, last_seen_at = $2 WHERE id = $1`, sessionID, now); err != nil {
			return domain.SessionDetail{}, fmt.Errorf("clear role for session %d: %w", sessionID, err)
		}
	} else if role != nil {
		if _, err := q.Exec(ctx, `UPDATE sessions SET role = $2, last_seen_at = $3 WHERE id = $1`, sessionID, *role, now); err != nil {
			return domain.SessionDetail{}, fmt.Errorf("set role for session %d: %w", sessionID, err)
		}
	}
	if pushPaused != nil {
		if *pushPaused {
			if _, err := q.Exec(ctx, `UPDATE sessions SET push_paused_at = COALESCE(push_paused_at, $2), last_seen_at = $2 WHERE id = $1`, sessionID, now); err != nil {
				return domain.SessionDetail{}, fmt.Errorf("pause push for session %d: %w", sessionID, err)
			}
		} else {
			if _, err := q.Exec(ctx, `UPDATE sessions SET push_paused_at = NULL, last_seen_at = $2 WHERE id = $1`, sessionID, now); err != nil {
				return domain.SessionDetail{}, fmt.Errorf("resume push for session %d: %w", sessionID, err)
			}
		}
	}
	return r.GetSessionByID(ctx, sessionID)
}

func (r *SessionRepo) UpdateSessionReasoning(ctx context.Context, sessionID int64, reasoning string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET reasoning = $2, last_seen_at = $3
		WHERE id = $1
	`, sessionID, reasoning, now)
	if err != nil {
		return fmt.Errorf("update reasoning for session %d: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const sessionDetailSelect = `
	SELECT s.id, s.agent_id, s.code, s.role, s.session_key, s.adapter, s.wake_mode,
	       s.started_at, s.last_seen_at, s.ended_at, s.end_reason, s.relaunch_state,
	       s.pid, s.cwd, s.repo_remote, s.repo_root,
	       a.name, a.agent_type, a.repo,
	       m.id, m.name, m.owner_user_id
	FROM sessions s
	JOIN agents a ON a.id = s.agent_id
	JOIN machines m ON m.id = a.machine_id
`

func scanSessionDetail(row rowScanner) (domain.SessionDetail, error) {
	var (
		out      domain.SessionDetail
		role     *string
		sessKey  *string
		endRsn   *string
		cwd      *string
		remote   *string
		repoRoot *string
	)
	err := row.Scan(
		&out.ID, &out.AgentID, &out.Code, &role, &sessKey, &out.Adapter, &out.WakeMode,
		&out.StartedAt, &out.LastSeenAt, &out.EndedAt, &endRsn, &out.RelaunchState,
		&out.PID, &cwd, &remote, &repoRoot,
		&out.AgentName, &out.AgentType, &out.Repo,
		&out.MachineID, &out.MachineName, &out.OwnerUserID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionDetail{}, domain.ErrNotFound
		}
		return domain.SessionDetail{}, fmt.Errorf("scan session detail: %w", err)
	}
	fillSessionOptionals(&out.Session, role, sessKey, endRsn, cwd, remote, repoRoot)
	return out, nil
}

func fillSessionOptionals(out *domain.Session, role, sessKey, endRsn, cwd, remote, repoRoot *string) {
	if role != nil {
		out.Role = *role
	}
	if sessKey != nil {
		out.SessionKey = *sessKey
	}
	if endRsn != nil {
		out.EndReason = *endRsn
	}
	if cwd != nil {
		out.CWD = *cwd
	}
	if remote != nil {
		out.RepoRemote = *remote
	}
	if repoRoot != nil {
		out.RepoRoot = *repoRoot
	}
}
