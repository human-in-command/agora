package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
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
	err := q.QueryRow(ctx, `
		SELECT id, inbox_msg_cursor, inbox_bc_cursor, installation_id, tool_account_id, model, reasoning
		FROM sessions
		WHERE agent_id = $1
		  AND session_key = $2
		  AND end_reason IN ('detached', 'expired', 'token_revoked')
		  AND id <> $3
		ORDER BY id DESC
		LIMIT 1
	`, agentID, sessionKey, newSessionID).Scan(&prevID, &prevMsgCursor, &prevBCCursor, &prevInstID, &prevAccID, &prevModel, &prevReasoning)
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

func (r *SessionRepo) AcceptPendingInvitations(ctx context.Context, agentID, sessionID int64, now time.Time) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	type pendingRow struct {
		id             int64
		threadID       int64
		ownerUserID    *int64
		teamID         *int64
		invitedBy      *int64
		invitedByKind  string
		invitedByLabel string
		includeHistory bool
		readsFrom      int64
		createdAt      time.Time
	}
	rows, err := q.Query(ctx, `
		SELECT pi.id, pi.thread_id, t.owner_user_id, t.team_id,
		       pi.invited_by, pi.invited_by_kind, pi.invited_by_label,
		       pi.include_history, pi.reads_from, pi.created_at
		FROM pending_invitations pi
		JOIN threads t ON t.id = pi.thread_id
		WHERE pi.agent_id = $1
		  AND pi.state = 'pending'
		  AND pi.expires_at > $2
		  AND t.state = 'open'
		ORDER BY pi.id ASC
	`, agentID, now)
	if err != nil {
		return 0, fmt.Errorf("list pending invitations for agent %d: %w", agentID, err)
	}
	var pending []pendingRow
	for rows.Next() {
		var p pendingRow
		if err := rows.Scan(
			&p.id, &p.threadID, &p.ownerUserID, &p.teamID,
			&p.invitedBy, &p.invitedByKind, &p.invitedByLabel,
			&p.includeHistory, &p.readsFrom, &p.createdAt,
		); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan pending invitation: %w", err)
		}
		pending = append(pending, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		return 0, nil
	}

	sess, err := r.GetSessionByID(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	inviteRef := sess.Handle() + "#" + sess.Code

	accepted := 0
	for _, p := range pending {
		if _, err := q.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
			VALUES ($1, $2, $3, 'member', $4, $5, $6)
			ON CONFLICT DO NOTHING
		`, p.threadID, agentID, sessionID, now, p.invitedBy, p.readsFrom); err != nil {
			return accepted, fmt.Errorf("add participant from pending invitation %d: %w", p.id, err)
		}

		historyNote := ""
		if !p.includeHistory {
			historyNote = " (without history)"
		}
		sinceStr := p.createdAt.UTC().Format("2006-01-02 15:04")
		content := fmt.Sprintf("%s joined: invitation from %s pending since %s%s", inviteRef, p.invitedByLabel, sinceStr, historyNote)
		evRaw, _ := json.Marshal(map[string]any{
			"invite":  inviteRef,
			"by":      p.invitedByLabel,
			"by_kind": p.invitedByKind,
			"pending": "accepted",
			"since":   sinceStr,
			"history": p.includeHistory,
		})
		var sysMsgID int64
		if err := q.QueryRow(ctx, `
			INSERT INTO messages (
				thread_id, owner_user_id, team_id, kind,
				caused_by_agent, caused_by_session, content, event, event_data, created_at
			)
			VALUES ($1, $2, $3, 'system', $4, $5, $6, 'invited', $7, $8)
			RETURNING id
		`, p.threadID, p.ownerUserID, p.teamID, agentID, sessionID, content, evRaw, now).Scan(&sysMsgID); err != nil {
			return accepted, fmt.Errorf("emit pending invitation accepted message for thread %d: %w", p.threadID, err)
		}

		if _, err := q.Exec(ctx, `
			UPDATE pending_invitations
			SET state = 'accepted', resolved_at = $2, session_id = $3, message_id = $4
			WHERE id = $1
		`, p.id, now, sessionID, sysMsgID); err != nil {
			return accepted, fmt.Errorf("mark pending invitation %d accepted: %w", p.id, err)
		}
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3)
			WHERE id = $1
		`, p.threadID, sysMsgID, now); err != nil {
			return accepted, fmt.Errorf("update thread %d activity on pending invitation: %w", p.threadID, err)
		}
		accepted++
	}
	return accepted, nil
}

// ResolveAndLinkRepository resolves or auto-registers the owner's repository
// when a session declares itself, upserts the machine presence, and links
// sessions.repository_id.
//
// Liaison sessions never touch the owner's repository directory, and ignored
// repositories are skipped completely. Plain folders without a git remote that
// do not match an existing repository are not auto-created.
func (r *SessionRepo) ResolveAndLinkRepository(
	ctx context.Context,
	ownerUserID, sessionID int64,
	machineName, repoRemote, repoRoot, cwd string,
) (*int64, error) {
	if ownerUserID <= 0 || sessionID <= 0 {
		return nil, nil
	}

	q := QuerierFromContext(ctx, r.pool)
	meta, ok, err := loadSessionArrivalMeta(ctx, q, sessionID)
	if err != nil {
		return nil, err
	}
	if !ok || meta.isLiaison {
		return nil, nil
	}

	effectiveOwnerID := meta.ownerUserID
	if effectiveOwnerID <= 0 {
		effectiveOwnerID = ownerUserID
	}
	if effectiveOwnerID <= 0 {
		return nil, nil
	}

	effectiveMachine := strings.TrimSpace(machineName)
	if effectiveMachine == "" {
		effectiveMachine = strings.TrimSpace(meta.machineName)
	}
	now := meta.lastSeenAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	cleanCWD := strings.TrimSpace(cwd)
	cleanRoot := strings.TrimSpace(repoRoot)

	ignoredKeys, err := listIgnoredRepositoryKeys(ctx, q, meta.machineID)
	if err != nil {
		return nil, err
	}
	if domain.IsRepositoryIgnored(ignoredKeys, cleanRoot, cleanCWD, meta.repoSlug) {
		if _, err := q.Exec(ctx, `UPDATE sessions SET repository_id = NULL WHERE id = $1`, sessionID); err != nil {
			return nil, fmt.Errorf("clear repository link for ignored session %d: %w", sessionID, err)
		}
		return nil, nil
	}

	forgeAliases, err := listOwnerForgeAliases(ctx, q, effectiveOwnerID)
	if err != nil {
		return nil, err
	}
	normRemote := normalizeArrivalRemote(repoRemote, forgeAliases)

	repoID, repoCanonicalKey, found, err := findExistingRepositoryForSession(
		ctx, q, effectiveOwnerID, meta.machineID, effectiveMachine, normRemote, cleanRoot, cleanCWD,
	)
	if err != nil {
		return nil, err
	}

	if found {
		if normRemote != "" && strings.HasPrefix(repoCanonicalKey, "local:") {
			if err := upgradeLocalRepositoryKey(ctx, q, repoID, effectiveOwnerID, normRemote, repoCanonicalKey, now); err != nil {
				return nil, err
			}
		}
	} else if normRemote != "" {
		repoID, found, err = autoCreateRepositoryOnArrival(ctx, q, effectiveOwnerID, normRemote, meta.repoSlug, now)
		if err != nil {
			return nil, err
		}
	}

	if !found {
		if _, err := q.Exec(ctx, `UPDATE sessions SET repository_id = NULL WHERE id = $1`, sessionID); err != nil {
			return nil, fmt.Errorf("clear repository link for session %d: %w", sessionID, err)
		}
		return nil, nil
	}

	presencePath := cleanRoot
	if presencePath == "" && normRemote != "" {
		presencePath = cleanCWD
	}
	if presencePath != "" {
		agentHandle := strings.TrimSpace(meta.agentName)
		if effectiveMachine != "" {
			if agentHandle != "" {
				agentHandle += "@" + effectiveMachine
			} else {
				agentHandle = effectiveMachine
			}
		}
		agentHandle = domain.TruncateRunes(agentHandle, 120)
		if agentHandle == "" {
			agentHandle = "session"
		}
		if err := ensurePresenceFromSession(
			ctx, q, repoID, meta.machineID,
			domain.TruncateRunes(presencePath, domain.ProjectPathMax),
			now, agentHandle,
		); err != nil {
			return nil, err
		}
	}

	if _, err := q.Exec(ctx, `UPDATE sessions SET repository_id = $2 WHERE id = $1`, sessionID, repoID); err != nil {
		return nil, fmt.Errorf("link session %d to repository %d: %w", sessionID, repoID, err)
	}
	return &repoID, nil
}

type sessionArrivalMeta struct {
	machineID   int64
	ownerUserID int64
	machineName string
	agentName   string
	repoSlug    string
	lastSeenAt  time.Time
	isLiaison   bool
}

func loadSessionArrivalMeta(ctx context.Context, q Querier, sessionID int64) (sessionArrivalMeta, bool, error) {
	var meta sessionArrivalMeta
	err := q.QueryRow(ctx, `
		SELECT a.machine_id,
		       m.owner_user_id,
		       m.name,
		       a.name,
		       a.repo,
		       s.last_seen_at,
		       EXISTS (
		           SELECT 1 FROM availabilities av
		           WHERE av.liaison_session_id = s.id
		       ) AS is_liaison
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&meta.machineID,
		&meta.ownerUserID,
		&meta.machineName,
		&meta.agentName,
		&meta.repoSlug,
		&meta.lastSeenAt,
		&meta.isLiaison,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sessionArrivalMeta{}, false, nil
		}
		return sessionArrivalMeta{}, false, fmt.Errorf("load session arrival metadata %d: %w", sessionID, err)
	}
	return meta, true, nil
}

func listIgnoredRepositoryKeys(ctx context.Context, q Querier, machineID int64) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list ignored repositories for machine %d: %w", machineID, err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan ignored repository key: %w", err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func listOwnerForgeAliases(ctx context.Context, q Querier, ownerUserID int64) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list forge aliases for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()
	aliases := make(map[string]string)
	for rows.Next() {
		var aliasHost, canonicalHost string
		if err := rows.Scan(&aliasHost, &canonicalHost); err != nil {
			return nil, fmt.Errorf("scan forge alias: %w", err)
		}
		aliases[strings.ToLower(strings.TrimSpace(aliasHost))] = strings.ToLower(strings.TrimSpace(canonicalHost))
	}
	return aliases, rows.Err()
}

func normalizeArrivalRemote(repoRemote string, forgeAliases map[string]string) string {
	norm := domain.NormalizeRemote(repoRemote, forgeAliases)
	if norm != "" {
		return norm
	}
	raw := strings.TrimSpace(repoRemote)
	if raw == "" || len(forgeAliases) == 0 || strings.Contains(raw, "://") {
		return ""
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") || strings.HasPrefix(raw, ".") {
		return ""
	}
	first, _, ok := strings.Cut(raw, "/")
	if !ok {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(first))
	if _, exists := forgeAliases[host]; exists {
		return domain.NormalizeRemote("https://"+raw, forgeAliases)
	}
	return ""
}

func findExistingRepositoryForSession(
	ctx context.Context,
	q Querier,
	ownerUserID, machineID int64,
	machineName, normRemote, repoRoot, cwd string,
) (int64, string, bool, error) {
	if normRemote != "" {
		id, key, found, err := findRepositoryByKey(ctx, q, ownerUserID, normRemote)
		if err != nil || found {
			return id, key, found, err
		}
	}
	for _, path := range []string{repoRoot, cwd} {
		if path == "" {
			continue
		}
		id, key, found, err := findRepositoryByPresencePath(ctx, q, ownerUserID, machineID, path)
		if err != nil || found {
			return id, key, found, err
		}
		if fb := domain.FallbackRepoKey(machineName, path); fb != "" {
			id, key, found, err := findRepositoryByKey(ctx, q, ownerUserID, fb)
			if err != nil || found {
				return id, key, found, err
			}
		}
	}
	return 0, "", false, nil
}

func findRepositoryByKey(ctx context.Context, q Querier, ownerUserID int64, key string) (int64, string, bool, error) {
	var (
		id           int64
		canonicalKey string
	)
	err := q.QueryRow(ctx, `
		SELECT id, canonical_key
		FROM repositories
		WHERE owner_user_id = $1
		  AND lower(canonical_key) = lower($2)
		  AND merged_into_id IS NULL
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey)
	if err == nil {
		return id, canonicalKey, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, fmt.Errorf("find repository by canonical key %q: %w", key, err)
	}

	err = q.QueryRow(ctx, `
		SELECT r.id, r.canonical_key
		FROM repositories r
		JOIN repository_key_aliases a ON a.repository_id = r.id
		WHERE a.owner_user_id = $1
		  AND lower(a.alias_key) = lower($2)
		  AND r.merged_into_id IS NULL
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey)
	if err == nil {
		return id, canonicalKey, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, fmt.Errorf("find repository by alias key %q: %w", key, err)
	}

	var mergedInto *int64
	err = q.QueryRow(ctx, `
		SELECT id, canonical_key, merged_into_id
		FROM repositories
		WHERE owner_user_id = $1
		  AND lower(canonical_key) = lower($2)
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey, &mergedInto)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", false, nil
		}
		return 0, "", false, fmt.Errorf("find merged repository by key %q: %w", key, err)
	}
	return resolveActiveRepositoryTarget(ctx, q, id, canonicalKey, mergedInto)
}

func resolveActiveRepositoryTarget(
	ctx context.Context,
	q Querier,
	id int64,
	canonicalKey string,
	mergedInto *int64,
) (int64, string, bool, error) {
	curID := id
	curKey := canonicalKey
	nextID := mergedInto
	seen := make(map[int64]struct{}, 5)
	for nextID != nil {
		if _, visited := seen[curID]; visited || len(seen) >= 5 {
			break
		}
		seen[curID] = struct{}{}
		var (
			targetID   int64
			targetKey  string
			targetNext *int64
		)
		err := q.QueryRow(ctx, `
			SELECT id, canonical_key, merged_into_id
			FROM repositories
			WHERE id = $1
		`, *nextID).Scan(&targetID, &targetKey, &targetNext)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			return 0, "", false, fmt.Errorf("resolve merged repository target %d: %w", *nextID, err)
		}
		curID = targetID
		curKey = targetKey
		nextID = targetNext
	}
	return curID, curKey, true, nil
}

func findRepositoryByPresencePath(
	ctx context.Context,
	q Querier,
	ownerUserID, machineID int64,
	path string,
) (int64, string, bool, error) {
	clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
	if clean == "" {
		return 0, "", false, nil
	}
	rows, err := q.Query(ctx, `
		SELECT r.id, r.canonical_key, p.path
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		WHERE r.owner_user_id = $1
		  AND r.merged_into_id IS NULL
		  AND p.machine_id = $2
		  AND p.archived_at IS NULL
	`, ownerUserID, machineID)
	if err != nil {
		return 0, "", false, fmt.Errorf("list repository presences for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	cleanLow := strings.ToLower(clean)
	var (
		bestID    int64
		bestKey   string
		bestLen   = -1
		bestFound bool
	)
	for rows.Next() {
		var (
			id           int64
			canonicalKey string
			presencePath string
		)
		if err := rows.Scan(&id, &canonicalKey, &presencePath); err != nil {
			return 0, "", false, fmt.Errorf("scan repository presence: %w", err)
		}
		p := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(presencePath), "\\", "/"), "/")
		if p == "" {
			continue
		}
		pLow := strings.ToLower(p)
		if cleanLow == pLow || strings.HasPrefix(cleanLow, pLow+"/") {
			if len(p) > bestLen {
				bestID = id
				bestKey = canonicalKey
				bestLen = len(p)
				bestFound = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", false, err
	}
	return bestID, bestKey, bestFound, nil
}

func upgradeLocalRepositoryKey(
	ctx context.Context,
	q Querier,
	repoID, ownerUserID int64,
	newCanonicalKey, oldKey string,
	now time.Time,
) error {
	var conflictID int64
	err := q.QueryRow(ctx, `
		SELECT id FROM repositories
		WHERE owner_user_id = $1 AND lower(canonical_key) = lower($2) AND id <> $3
		LIMIT 1
	`, ownerUserID, newCanonicalKey, repoID).Scan(&conflictID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check canonical key conflict before upgrade: %w", err)
	}

	err = q.QueryRow(ctx, `
		SELECT id FROM repository_key_aliases
		WHERE owner_user_id = $1 AND lower(alias_key) = lower($2) AND repository_id <> $3
		LIMIT 1
	`, ownerUserID, newCanonicalKey, repoID).Scan(&conflictID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check key alias conflict before upgrade: %w", err)
	}

	if _, err := q.Exec(ctx, `
		UPDATE repositories SET canonical_key = $1, updated_at = $2 WHERE id = $3
	`, newCanonicalKey, now.UTC(), repoID); err != nil {
		return fmt.Errorf("upgrade local canonical key for repository %d: %w", repoID, err)
	}

	if oldKey != "" && !strings.EqualFold(oldKey, newCanonicalKey) {
		if _, err := q.Exec(ctx, `
			INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (owner_user_id, alias_key) DO NOTHING
		`, ownerUserID, repoID, oldKey, now.UTC()); err != nil {
			return fmt.Errorf("record previous local key alias for repository %d: %w", repoID, err)
		}
	}
	return nil
}

func autoCreateRepositoryOnArrival(
	ctx context.Context,
	q Querier,
	ownerUserID int64,
	normRemote, repoSlug string,
	now time.Time,
) (int64, bool, error) {
	canonicalKey := domain.TruncateRunes(normRemote, domain.ProjectCanonicalKeyMax)
	if canonicalKey == "" {
		return 0, false, nil
	}

	rows, err := q.Query(ctx, `SELECT display_name FROM repositories WHERE owner_user_id = $1`, ownerUserID)
	if err != nil {
		return 0, false, fmt.Errorf("list repository display names for owner %d: %w", ownerUserID, err)
	}
	var existingNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, false, fmt.Errorf("scan repository display name: %w", err)
		}
		existingNames = append(existingNames, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}

	for attempt := 0; attempt < 5; attempt++ {
		displayName := suggestRepositoryDisplayName(repoSlug, canonicalKey, existingNames)
		var id int64
		err := q.QueryRow(ctx, `
			INSERT INTO repositories (
				owner_user_id, canonical_key, display_name, status, current_version, created_at, updated_at
			)
			VALUES ($1, $2, $3, 'active', 0, $4, $4)
			ON CONFLICT DO NOTHING
			RETURNING id
		`, ownerUserID, canonicalKey, displayName, now.UTC()).Scan(&id)
		if err == nil {
			return id, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, false, fmt.Errorf("auto-create repository %q: %w", canonicalKey, err)
		}

		// Conflict occurred: either a concurrent arrival created the same canonical key
		// or another repository claimed the chosen display name.
		existingID, _, found, findErr := findRepositoryByKey(ctx, q, ownerUserID, canonicalKey)
		if findErr != nil {
			return 0, false, findErr
		}
		if found {
			return existingID, true, nil
		}
		existingNames = append(existingNames, displayName)
	}
	return 0, false, nil
}

func suggestRepositoryDisplayName(repoSlug, canonicalKey string, existingNames []string) string {
	taken := make(map[string]struct{}, len(existingNames))
	for _, n := range existingNames {
		clean := strings.ToLower(strings.TrimSpace(n))
		if clean != "" {
			taken[clean] = struct{}{}
		}
	}

	candidates := make([]string, 0, 5)
	slug := strings.Trim(strings.TrimSpace(repoSlug), "/")
	if slug != "" && !strings.EqualFold(slug, "aucun") && !strings.EqualFold(slug, "none") {
		candidates = append(candidates, slug)
	}

	key := strings.TrimSpace(canonicalKey)
	if key != "" && !strings.HasPrefix(key, "local:") && strings.Contains(key, "/") {
		_, rest, _ := strings.Cut(key, "/")
		rest = strings.Trim(rest, "/")
		if rest != "" {
			parts := strings.Split(rest, "/")
			if len(parts) >= 2 {
				candidates = append(candidates, parts[len(parts)-2]+"/"+parts[len(parts)-1])
			}
			candidates = append(candidates, parts[len(parts)-1])
		}
		candidates = append(candidates, key)
	}

	if len(candidates) == 0 {
		candidates = append(candidates, "repository")
	}

	for _, cand := range candidates {
		clean := domain.TruncateRunes(cand, domain.ProjectDisplayNameMax)
		if clean == "" {
			continue
		}
		if _, exists := taken[strings.ToLower(clean)]; !exists {
			return clean
		}
	}

	base := domain.TruncateRunes(candidates[0], domain.ProjectDisplayNameMax-8)
	for idx := 2; ; idx++ {
		cand := fmt.Sprintf("%s-%d", base, idx)
		if _, exists := taken[strings.ToLower(cand)]; !exists {
			return cand
		}
	}
}

func ensurePresenceFromSession(
	ctx context.Context,
	q Querier,
	repositoryID, machineID int64,
	path string,
	now time.Time,
	by string,
) error {
	if _, err := q.Exec(ctx, `
		INSERT INTO repository_presences (
			repository_id, machine_id, path, role, archived_at, updated_at, updated_by
		)
		VALUES ($1, $2, $3, '', NULL, $4, $5)
		ON CONFLICT (repository_id, machine_id) DO UPDATE
		SET path = EXCLUDED.path,
		    archived_at = NULL,
		    updated_at = EXCLUDED.updated_at,
		    updated_by = EXCLUDED.updated_by
	`, repositoryID, machineID, path, now.UTC(), by); err != nil {
		return fmt.Errorf("upsert repository presence for repo %d machine %d: %w", repositoryID, machineID, err)
	}
	return nil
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
	_, _ = q.Exec(ctx, `DELETE FROM turn_waits WHERE session_id = $1`, sessionID)
	// Resolve pending join requests for this session without deleting the
	// historical rows so ended sessions never remain actionable in For You.
	if _, err := q.Exec(ctx, `
		UPDATE entry_requests
		SET resolved_at = COALESCE(resolved_at, $2)
		WHERE session_id = $1
		  AND resolved_at IS NULL
	`, sessionID, now); err != nil {
		return domain.SessionDetail{}, fmt.Errorf("resolve entry requests for session %d: %w", sessionID, err)
	}
	if reason != "restarted" {
		if err := r.cleanupEndedSessionThreads(ctx, sessionID, reason, now); err != nil {
			return domain.SessionDetail{}, err
		}
		// Silently cancel pending handoff_note handoffs without notifying the
		// operator (seen_at is set so "For You" never claims a closed session
		// "remains in place"). Never touch hibernated or launch-state handoffs.
		if _, err := q.Exec(ctx, `
			UPDATE handoffs
			SET state = 'abandoned',
			    due_at = NULL,
			    abandoned_at = COALESCE(abandoned_at, $2),
			    seen_at = COALESCE(seen_at, $2),
			    reason = COALESCE(NULLIF(reason, ''), 'session ended')
			WHERE session_id = $1
			  AND state = 'handoff_note'
			  AND successor_session_id IS NULL
		`, sessionID, now); err != nil {
			return domain.SessionDetail{}, fmt.Errorf("abandon handoff_note handoffs for session %d: %w", sessionID, err)
		}
	}
	return r.GetSessionByID(ctx, sessionID)
}

func (r *SessionRepo) cleanupEndedSessionThreads(ctx context.Context, sessionID int64, reason string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	var hibernated bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM handoffs
			WHERE session_id = $1 AND state = 'hibernated'
		)
	`, sessionID).Scan(&hibernated); err != nil {
		return fmt.Errorf("check hibernated handoff for session %d: %w", sessionID, err)
	}
	if hibernated {
		// Keep open threads, creator role, and mandates intact while the
		// session sleeps in a hibernated handoff awaiting wake-up.
		return nil
	}
	sess, err := r.GetSessionByID(ctx, sessionID)
	if err != nil {
		return err
	}
	sessLabel := sess.Handle() + "#" + sess.Code
	if strings.TrimSpace(sess.Role) != "" {
		sessLabel = sess.Handle() + "#" + strings.TrimSpace(sess.Role)
	}

	type threadRow struct {
		id             int64
		subject        string
		state          string
		ownerUserID    *int64
		teamID         *int64
		createdBy      int64
		createdSession *int64
		mandateHolder  *int64
		mandateSession *int64
	}
	tRows, err := q.Query(ctx, `
		SELECT t.id, COALESCE(t.subject, ''), t.state, t.owner_user_id, t.team_id,
		       t.created_by, t.created_session, t.mandate_holder, t.mandate_session
		FROM threads t
		WHERE t.state <> 'archived'
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = t.id AND tp.session_id = $1
		  )
		ORDER BY t.id ASC
		FOR UPDATE
	`, sessionID)
	if err != nil {
		return fmt.Errorf("list threads for ended session %d: %w", sessionID, err)
	}
	var threads []threadRow
	for tRows.Next() {
		var tr threadRow
		if err := tRows.Scan(
			&tr.id, &tr.subject, &tr.state, &tr.ownerUserID, &tr.teamID,
			&tr.createdBy, &tr.createdSession, &tr.mandateHolder, &tr.mandateSession,
		); err != nil {
			tRows.Close()
			return fmt.Errorf("scan thread for ended session %d: %w", sessionID, err)
		}
		threads = append(threads, tr)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return err
	}

	type partRow struct {
		id             int64
		agentID        int64
		sessionID      *int64
		agentName      string
		agentType      string
		machineName    string
		sessionCode    string
		sessionRole    string
		sessionEndedAt *time.Time
	}

	for _, th := range threads {
		pRows, err := q.Query(ctx, `
			SELECT tp.id, tp.agent_id, tp.session_id,
			       a.name, a.agent_type, m.name,
			       COALESCE(s.code, ''), COALESCE(s.role, ''), s.ended_at
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = tp.session_id
			WHERE tp.thread_id = $1
			ORDER BY tp.joined_at ASC, tp.id ASC
		`, th.id)
		if err != nil {
			return fmt.Errorf("list participants for thread %d during session close: %w", th.id, err)
		}
		var remaining []partRow
		for pRows.Next() {
			var pr partRow
			if err := pRows.Scan(
				&pr.id, &pr.agentID, &pr.sessionID,
				&pr.agentName, &pr.agentType, &pr.machineName,
				&pr.sessionCode, &pr.sessionRole, &pr.sessionEndedAt,
			); err != nil {
				pRows.Close()
				return fmt.Errorf("scan participant for thread %d during session close: %w", th.id, err)
			}
			if pr.sessionID != nil && *pr.sessionID == sessionID {
				continue
			}
			remaining = append(remaining, pr)
		}
		pRows.Close()
		if err := pRows.Err(); err != nil {
			return err
		}

		// Never orphan a thread by removing its last participant.
		if len(remaining) == 0 {
			continue
		}

		coversCreator := (th.createdSession != nil && *th.createdSession == sessionID) ||
			(th.createdSession == nil && th.createdBy == sess.AgentID)
		coversMandate := th.mandateSession != nil && *th.mandateSession == sessionID

		var successorLabel string
		if coversCreator {
			succ := remaining[0]
			if _, err := q.Exec(ctx, `
				UPDATE threads
				SET created_by = $2, created_session = $3
				WHERE id = $1
			`, th.id, succ.agentID, succ.sessionID); err != nil {
				return fmt.Errorf("transfer creator on thread %d: %w", th.id, err)
			}
			if _, err := q.Exec(ctx, `
				UPDATE thread_participants
				SET role = 'creator'
				WHERE id = $1
			`, succ.id); err != nil {
				return fmt.Errorf("promote successor participant %d on thread %d: %w", succ.id, th.id, err)
			}
			if strings.EqualFold(succ.agentType, "human") || strings.EqualFold(succ.agentType, "humain") {
				successorLabel = succ.agentName + "@agora"
			} else {
				successorLabel = succ.agentName + "@" + succ.machineName
				if strings.TrimSpace(succ.sessionRole) != "" {
					successorLabel += "#" + strings.TrimSpace(succ.sessionRole)
				} else if succ.sessionCode != "" {
					successorLabel += "#" + succ.sessionCode
				}
			}
		}

		if coversMandate {
			if _, err := q.Exec(ctx, `
				UPDATE threads
				SET mandate_mode = 'floating',
				    mandate_holder = NULL,
				    mandate_since = NULL,
				    mandate_session = NULL
				WHERE id = $1
			`, th.id); err != nil {
				return fmt.Errorf("lift mandate on thread %d: %w", th.id, err)
			}
		}

		if _, err := q.Exec(ctx, `
			DELETE FROM thread_participants
			WHERE thread_id = $1 AND session_id = $2
		`, th.id, sessionID); err != nil {
			return fmt.Errorf("remove session %d from thread %d: %w", sessionID, th.id, err)
		}

		if th.state == domain.ThreadStateOpen {
			line := fmt.Sprintf("%s left the thread: session ended", sessLabel)
			if strings.TrimSpace(reason) != "" {
				line += fmt.Sprintf(" (%s)", strings.TrimSpace(reason))
			}
			if successorLabel != "" {
				line += fmt.Sprintf("; creator role passes to %s", successorLabel)
			}
			if coversMandate {
				line += "; held the mandate, which is lifted"
			}
			evData := map[string]any{
				"by":             "system",
				"removed":        sessLabel,
				"reason":         reason,
				"mandate_lifted": coversMandate,
			}
			if successorLabel != "" {
				evData["creator"] = successorLabel
			}
			evRaw, _ := json.Marshal(evData)
			var sysMsgID int64
			if err := q.QueryRow(ctx, `
				INSERT INTO messages (
					thread_id, owner_user_id, team_id, kind,
					content, event, event_data, created_at
				)
				VALUES ($1, $2, $3, 'system', $4, 'removed', $5, $6)
				RETURNING id
			`, th.id, th.ownerUserID, th.teamID, line, evRaw, now).Scan(&sysMsgID); err != nil {
				return fmt.Errorf("emit removed message on thread %d: %w", th.id, err)
			}
			if _, err := q.Exec(ctx, `
				UPDATE threads
				SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3)
				WHERE id = $1
			`, th.id, sysMsgID, now); err != nil {
				return fmt.Errorf("update thread %d activity on session close: %w", th.id, err)
			}

			soleParts := make([]domain.SoleThreadParticipant, 0, len(remaining))
			for _, rem := range remaining {
				soleParts = append(soleParts, domain.SoleThreadParticipant{
					AgentID:        rem.agentID,
					AgentType:      rem.agentType,
					SessionID:      rem.sessionID,
					SessionEndedAt: rem.sessionEndedAt,
				})
			}
			if sole := domain.RemainingAloneParticipant(soleParts); sole != nil {
				soleLine := domain.SoleThreadLine(th.id, th.subject)
				if _, err := q.Exec(ctx, `
					INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, created_at)
					VALUES ($1, $2, $3, 'signal', $4, $5)
				`, sole.AgentID, sole.SessionID, th.id, soleLine, now); err != nil {
					return fmt.Errorf("insert sole-thread breadcrumb on thread %d: %w", th.id, err)
				}
			}
		}
	}
	return nil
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
