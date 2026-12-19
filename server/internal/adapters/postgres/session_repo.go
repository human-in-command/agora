package postgres

// Session persistence: agents, session CRUD, attachments, patches and
// detail scanning.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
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
	var existing domain.Agent
	err := q.QueryRow(ctx, `
		SELECT id, machine_id, agent_type, name, repo, user_id, created_at, last_seen_at
		FROM agents
		WHERE machine_id = $1 AND name = $2
	`, machineID, name).Scan(
		&existing.ID, &existing.MachineID, &existing.AgentType, &existing.Name, &existing.Repo,
		&existing.UserID, &existing.CreatedAt, &existing.LastSeenAt,
	)
	if err == nil {
		if !strings.EqualFold(existing.AgentType, agentType) || !strings.EqualFold(existing.Repo, repo) {
			return domain.Agent{}, domain.Conflict(
				apiv3.CodeNameTakenOnMachine,
				fmt.Sprintf("Agent %q already exists on this machine as %s of repository %q.", name, existing.AgentType, existing.Repo),
				"Choose another name, or declare the agent_type and repo of the existing identity.",
			).WithDetails(map[string]any{
				"existing": map[string]any{
					"agent_type": existing.AgentType,
					"repo":       existing.Repo,
					"since":      existing.CreatedAt.UTC().Format(time.RFC3339Nano),
				},
			})
		}
		if _, err := q.Exec(ctx, `UPDATE agents SET last_seen_at = $2 WHERE id = $1`, existing.ID, now); err != nil {
			return domain.Agent{}, fmt.Errorf("touch agent %d: %w", existing.ID, err)
		}
		existing.LastSeenAt = now
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Agent{}, fmt.Errorf("lookup agent %q on machine %d: %w", name, machineID, err)
	}

	var out domain.Agent
	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, machine_id, agent_type, name, repo, user_id, created_at, last_seen_at
	`, machineID, agentType, name, repo, now).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt,
	)
	if err != nil {
		return domain.Agent{}, fmt.Errorf("create agent %q on machine %d: %w", name, machineID, err)
	}
	return out, nil
}

func (r *SessionRepo) CreateSession(ctx context.Context, s domain.Session) (domain.Session, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		roleParam     any
		keyParam      any
		cwdParam      any
		remoteParam   any
		rootParam     any
		contractParam any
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
	if len(s.TaskContract) > 0 {
		contractParam = s.TaskContract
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
			pid, cwd, repo_remote, repo_root, news_through, task_contract
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7, $7,
			COALESCE((SELECT max(id) FROM messages), 0),
			COALESCE((SELECT max(id) FROM breadcrumbs), 0),
			$8, $9, $10, $11, $12, $13
		)
		RETURNING id, agent_id, code, role, session_key, adapter, wake_mode,
		          started_at, last_seen_at, ended_at, end_reason, relaunch_state,
		          pid, cwd, repo_remote, repo_root, task_contract
	`, s.AgentID, s.Code, roleParam, keyParam, s.Adapter, wakeMode,
		s.StartedAt, s.PID, cwdParam, remoteParam, rootParam, s.NewsThrough, contractParam).Scan(
		&out.ID, &out.AgentID, &out.Code, &role, &sessKey, &out.Adapter, &out.WakeMode,
		&out.StartedAt, &out.LastSeenAt, &out.EndedAt, &endRsn, &out.RelaunchState,
		&out.PID, &cwd, &remote, &repoRoot, &out.TaskContract,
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

func (r *SessionRepo) FindRoleHolder(ctx context.Context, agentID int64, role string, excludeSessionID int64) (*domain.SessionDetail, error) {
	wantKey := domain.NormalizeRoleKey(role)
	if wantKey == "" {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, sessionDetailSelect+`
		WHERE s.agent_id = $1
		  AND s.ended_at IS NULL
		  AND s.role IS NOT NULL
		  AND ($2::bigint = 0 OR s.id <> $2)
		ORDER BY s.started_at ASC, s.id ASC
	`, agentID, excludeSessionID)
	if err != nil {
		return nil, fmt.Errorf("find role holder for agent %d: %w", agentID, err)
	}
	defer rows.Close()

	for rows.Next() {
		item, err := scanSessionDetail(rows)
		if err != nil {
			return nil, err
		}
		if domain.NormalizeRoleKey(item.Role) == wantKey {
			cp := item
			return &cp, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate role holders for agent %d: %w", agentID, err)
	}
	return nil, nil
}

func (r *SessionRepo) UpdateSessionAttachment(
	ctx context.Context,
	sessionID int64,
	pid *int,
	cwd, repoRemote, repoRoot string,
	fillRole *string,
	now time.Time,
) (domain.SessionDetail, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		cwdParam    any
		remoteParam any
		rootParam   any
		roleParam   any
	)
	if cwd != "" {
		cwdParam = cwd
	}
	if repoRemote != "" {
		remoteParam = repoRemote
	}
	if repoRoot != "" {
		rootParam = repoRoot
	}
	if fillRole != nil && *fillRole != "" {
		roleParam = *fillRole
	}
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET pid = COALESCE($2, pid),
		    cwd = COALESCE($3, cwd),
		    repo_remote = COALESCE($4, repo_remote),
		    repo_root = COALESCE($5, repo_root),
		    role = COALESCE(role, $6),
		    last_seen_at = $7
		WHERE id = $1
	`, sessionID, pid, cwdParam, remoteParam, rootParam, roleParam, now); err != nil {
		return domain.SessionDetail{}, fmt.Errorf("update attached session %d: %w", sessionID, err)
	}
	return r.GetSessionByID(ctx, sessionID)
}

func (r *SessionRepo) ResumeClosedSessionByKey(
	ctx context.Context,
	agentID int64,
	sessionKey string,
	newSessionID int64,
	now time.Time,
) (*domain.SessionDetail, error) {
	if sessionKey == "" {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var (
		prevID, prevMsgCursor, prevBCCursor int64
		prevInstID, prevAccID               *int64
		prevModel, prevReasoning            *string
	)
	resumable := domain.ResumableClosedEndReasons()
	resumableStrs := make([]string, len(resumable))
	for i, r := range resumable {
		resumableStrs[i] = string(r)
	}
	err := q.QueryRow(ctx, `
		SELECT id, inbox_msg_cursor, inbox_bc_cursor, installation_id, tool_account_id, model, reasoning
		FROM sessions
		WHERE agent_id = $1
		  AND session_key = $2
		  AND end_reason = ANY($4::text[])
		  AND id <> $3
		ORDER BY id DESC
		LIMIT 1
	`, agentID, sessionKey, newSessionID, resumableStrs).Scan(&prevID, &prevMsgCursor, &prevBCCursor, &prevInstID, &prevAccID, &prevModel, &prevReasoning)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("lookup closed session by key for agent %d: %w", agentID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET relaunch_of = $2, relaunch_state = 'restarted',
		    inbox_msg_cursor = $3, inbox_bc_cursor = $4,
		    installation_id = COALESCE(installation_id, $5), tool_account_id = COALESCE(tool_account_id, $6),
		    model = COALESCE(model, $7), reasoning = COALESCE(reasoning, $8), last_seen_at = $9
		WHERE id = $1
	`, newSessionID, prevID, prevMsgCursor, prevBCCursor, prevInstID, prevAccID, prevModel, prevReasoning, now); err != nil {
		return nil, fmt.Errorf("resume closed session %d into %d: %w", prevID, newSessionID, err)
	}
	prev, err := r.GetSessionByID(ctx, prevID)
	if err != nil {
		return nil, err
	}
	return &prev, nil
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

func (r *SessionRepo) PatchSession(ctx context.Context, sessionID int64, role *string, clearRole bool, now time.Time) (domain.SessionDetail, error) {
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

func (r *SessionRepo) SetSessionTaskContract(ctx context.Context, sessionID int64, contractJSON []byte) error {
	q := QuerierFromContext(ctx, r.pool)
	var param any
	if len(contractJSON) > 0 {
		param = contractJSON
	}
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET task_contract = $2
		WHERE id = $1
	`, sessionID, param)
	if err != nil {
		return fmt.Errorf("set task_contract for session %d: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const sessionDetailSelect = `
	SELECT s.id, s.agent_id, s.code, s.role, s.session_key, s.adapter, s.wake_mode,
	       s.started_at, s.last_seen_at, s.ended_at, s.end_reason, s.relaunch_state,
	       s.pid, s.cwd, s.repo_remote, s.repo_root, s.task_contract,
	       a.name, a.agent_type, a.repo,
	       m.id, m.name, m.owner_user_id, EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state IN ('hibernated', 'launch'))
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
		&out.PID, &cwd, &remote, &repoRoot, &out.TaskContract,
		&out.AgentName, &out.AgentType, &out.Repo,
		&out.MachineID, &out.MachineName, &out.OwnerUserID, &out.Hibernated,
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
		out.EndReason = apiv3.SessionEndReason(*endRsn)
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
