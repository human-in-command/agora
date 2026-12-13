package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// WorkerRepo implements ports.WorkerRepository backed by PostgreSQL.
type WorkerRepo struct {
	pool    *pgxpool.Pool
	lockSem chan struct{}
}

var _ ports.WorkerRepository = (*WorkerRepo)(nil)
var _ ports.CreditAntiCascadeRepository = (*WorkerRepo)(nil)

// NewWorkerRepo creates a WorkerRepo bound to pool.
func NewWorkerRepo(pool *pgxpool.Pool) *WorkerRepo {
	// Cap concurrent advisory-lock holders below half of the pool size so
	// nested transactions inside worker ticks can never starve the pool.
	capLocks := 4
	if pool != nil {
		maxConns := int(pool.Config().MaxConns)
		if half := maxConns / 3; half < capLocks {
			capLocks = half
		}
	}
	if capLocks < 1 {
		capLocks = 1
	}
	return &WorkerRepo{
		pool:    pool,
		lockSem: make(chan struct{}, capLocks),
	}
}

// WithAdvisoryLock acquires a PostgreSQL session advisory lock on a dedicated
// pooled connection, executes fn, and unconditionally releases the lock and
// connection before returning. Returns acquired=false when another worker
// instance already holds lockKey.
func (r *WorkerRepo) WithAdvisoryLock(ctx context.Context, lockKey int64, fn func(ctx context.Context) error) (bool, error) {
	if r.lockSem != nil {
		select {
		case r.lockSem <- struct{}{}:
			defer func() { <-r.lockSem }()
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}

	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire advisory lock conn: %w", err)
	}
	defer conn.Release()

	var acquired bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&acquired); err != nil {
		return false, fmt.Errorf("try advisory lock %d: %w", lockKey, err)
	}
	if !acquired {
		return false, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockKey)
	}()

	if err := fn(ctx); err != nil {
		return true, err
	}
	return true, nil
}

// InsertSystemMessage inserts a system message into threadID if the thread is
// open (or recording its own cold-close transition), and updates the thread's
// last_message_id and last_activity_at.
func (r *WorkerRepo) InsertSystemMessage(
	ctx context.Context,
	threadID int64,
	content, event string,
	eventData []byte,
	causedByAgent, causedBySession *int64,
	now time.Time,
) (int64, bool, error) {
	return insertSystemMessage(ctx, QuerierFromContext(ctx, r.pool), threadID, content, event, eventData, causedByAgent, causedBySession, now)
}

func insertSystemMessage(
	ctx context.Context,
	q Querier,
	threadID int64,
	content, event string,
	eventData []byte,
	causedByAgent, causedBySession *int64,
	now time.Time,
) (int64, bool, error) {
	var (
		state       string
		ownerUserID *int64
		teamID      *int64
	)
	err := q.QueryRow(ctx, `
		SELECT state, owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&state, &ownerUserID, &teamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("load thread %d for system message: %w", threadID, err)
	}
	if state != domain.ThreadStateOpen && !(state == domain.ThreadStateClosed && event == "closed_cold") {
		return 0, false, nil
	}
	if teamID != nil {
		var show bool
		if content, eventData, show = domain.TeamThreadSystemLine(event, content, eventData); !show {
			return 0, false, nil
		}
	}

	var evPtr *string
	if event != "" {
		evPtr = &event
	}
	var dataArg any
	if len(eventData) > 0 {
		dataArg = eventData
	}

	var msgID int64
	err = q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		) VALUES ($1, $2, $3, 'system', $4, $5, $6, $7, $8, $9)
		RETURNING id
	`, threadID, ownerUserID, teamID, causedByAgent, causedBySession, content, evPtr, dataArg, now).Scan(&msgID)
	if err != nil {
		return 0, false, fmt.Errorf("insert system message in thread %d: %w", threadID, err)
	}

	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = $1,
		    last_activity_at = CASE WHEN state = 'open' THEN GREATEST(last_activity_at, $2) ELSE last_activity_at END
		WHERE id = $3
	`, msgID, now, threadID); err != nil {
		return 0, false, fmt.Errorf("update thread %d last_message_id: %w", threadID, err)
	}
	return msgID, true, nil
}

// GetThreadAudience loads the thread owner, team, and distinct participant
// machines and users for EventBus fan-out.
func (r *WorkerRepo) GetThreadAudience(ctx context.Context, threadID int64) (ports.WorkerThreadAudience, error) {
	q := QuerierFromContext(ctx, r.pool)
	out := ports.WorkerThreadAudience{ThreadID: threadID}
	err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&out.OwnerUserID, &out.TeamID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, domain.ErrNotFound
		}
		return out, fmt.Errorf("get thread %d audience: %w", threadID, err)
	}

	machSeen := make(map[int64]struct{})
	userSeen := make(map[int64]struct{})
	if out.OwnerUserID != nil && *out.OwnerUserID > 0 {
		userSeen[*out.OwnerUserID] = struct{}{}
		out.UserIDs = append(out.UserIDs, *out.OwnerUserID)
	}

	rows, err := q.Query(ctx, `
		SELECT DISTINCT m.id, m.owner_user_id
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE tp.thread_id = $1
	`, threadID)
	if err != nil {
		return out, fmt.Errorf("list thread %d participant audience: %w", threadID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var mid, uid int64
		if err := rows.Scan(&mid, &uid); err != nil {
			return out, fmt.Errorf("scan thread %d audience: %w", threadID, err)
		}
		if mid > 0 {
			if _, ok := machSeen[mid]; !ok {
				machSeen[mid] = struct{}{}
				out.MachineIDs = append(out.MachineIDs, mid)
			}
		}
		if uid > 0 {
			if _, ok := userSeen[uid]; !ok {
				userSeen[uid] = struct{}{}
				out.UserIDs = append(out.UserIDs, uid)
			}
		}
	}
	return out, rows.Err()
}

// InsertBreadcrumb inserts a delivery breadcrumb row.
func (r *WorkerRepo) InsertBreadcrumb(
	ctx context.Context,
	toAgent int64,
	toSession, threadID *int64,
	kind, line string,
	fromAgent *int64,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	line = domain.TruncateBreadcrumbLine(line)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, from_agent, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, toAgent, toSession, threadID, kind, line, fromAgent, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert breadcrumb: %w", err)
	}
	return id, nil
}

// --- 1. Wakeups ---

func (r *WorkerRepo) ListWakeupsOnClosedThreads(ctx context.Context) ([]ports.WorkerWakeupRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT w.id, w.thread_id, w.number, w.body, w.first_fire_at,
		       w.interval_seconds, COALESCE(w.days, ''), w.ends_at, w.next_fire_at,
		       w.fire_count, w.set_by_agent, w.set_by_session,
		       a.name || '@' || m.name,
		       t.state, t.scope, t.owner_user_id, t.team_id
		FROM wakeups w
		JOIN threads t ON t.id = w.thread_id
		JOIN agents a ON a.id = w.set_by_agent
		JOIN machines m ON m.id = a.machine_id
		WHERE w.state = 'active' AND t.state <> 'open'
		ORDER BY w.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list wakeups on closed threads: %w", err)
	}
	defer rows.Close()
	return scanWorkerWakeupRows(rows)
}

func (r *WorkerRepo) ClaimDueWakeups(ctx context.Context, now time.Time, limit int) ([]ports.WorkerWakeupRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = 100
	}
	rows, err := q.Query(ctx, `
		SELECT w.id, w.thread_id, w.number, w.body, w.first_fire_at,
		       w.interval_seconds, COALESCE(w.days, ''), w.ends_at, w.next_fire_at,
		       w.fire_count, w.set_by_agent, w.set_by_session,
		       a.name || '@' || m.name,
		       t.state, t.scope, t.owner_user_id, t.team_id
		FROM wakeups w
		JOIN threads t ON t.id = w.thread_id
		JOIN agents a ON a.id = w.set_by_agent
		JOIN machines m ON m.id = a.machine_id
		JOIN users u ON u.id = m.owner_user_id
		WHERE w.state = 'active'
		  AND w.next_fire_at <= $1
		  AND NOT u.wakeups_paused
		ORDER BY w.next_fire_at ASC, w.id ASC
		LIMIT $2
		FOR UPDATE OF w SKIP LOCKED
	`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("claim due wakeups: %w", err)
	}
	defer rows.Close()
	return scanWorkerWakeupRows(rows)
}

func scanWorkerWakeupRows(rows pgx.Rows) ([]ports.WorkerWakeupRow, error) {
	var out []ports.WorkerWakeupRow
	for rows.Next() {
		var w ports.WorkerWakeupRow
		if err := rows.Scan(
			&w.ID, &w.ThreadID, &w.Number, &w.Body, &w.FirstFireAt,
			&w.IntervalSeconds, &w.Days, &w.EndsAt, &w.NextFireAt,
			&w.FireCount, &w.SetByAgent, &w.SetBySession,
			&w.SetByHandle, &w.ThreadState, &w.ThreadScope,
			&w.ThreadOwnerID, &w.ThreadTeamID,
		); err != nil {
			return nil, fmt.Errorf("scan wakeup row: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) CountWakeupRecipients(ctx context.Context, threadID int64) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var total int
	err := q.QueryRow(ctx, `
		SELECT (
			SELECT COUNT(DISTINCT s.id)
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			JOIN sessions s ON s.agent_id = a.id
			WHERE tp.thread_id = $1
			  AND a.agent_type <> 'human'
			  AND s.ended_at IS NULL
			  AND (tp.session_id IS NULL OR tp.session_id = s.id)
		) + (
			SELECT COUNT(DISTINCT h.id)
			FROM thread_participants tp
			JOIN handoffs h ON h.session_id = tp.session_id
			WHERE tp.thread_id = $1
			  AND h.state = 'hibernated'
		)
	`, threadID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("count wakeup recipients in thread %d: %w", threadID, err)
	}
	return total, nil
}

func (r *WorkerRepo) MarkWakeupFired(
	ctx context.Context,
	id int64,
	msgID int64,
	listeningCount int,
	nextFireAt *time.Time,
	state, endReason string,
	now time.Time,
) error {
	q := QuerierFromContext(ctx, r.pool)
	var (
		finishedAt *time.Time
		reasonPtr  *string
	)
	if state != domain.WakeupStateActive {
		finishedAt = &now
		if endReason != "" {
			reasonPtr = &endReason
		}
	}
	_, err := q.Exec(ctx, `
		UPDATE wakeups
		SET fire_count = fire_count + 1,
		    last_fired_at = $1,
		    last_message_id = $2,
		    last_delivered_count = $3,
		    next_fire_at = $4,
		    state = $5,
		    end_reason = $6,
		    finished_at = $7
		WHERE id = $8 AND state = 'active'
	`, now, msgID, listeningCount, nextFireAt, state, reasonPtr, finishedAt, id)
	if err != nil {
		return fmt.Errorf("mark wakeup %d fired: %w", id, err)
	}
	return nil
}

func (r *WorkerRepo) StopWakeup(ctx context.Context, id int64, state, endReason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reasonPtr *string
	if endReason != "" {
		reasonPtr = &endReason
	}
	tag, err := q.Exec(ctx, `
		UPDATE wakeups
		SET state = $1,
		    end_reason = $2,
		    next_fire_at = NULL,
		    finished_at = $3
		WHERE id = $4 AND state = 'active'
	`, state, reasonPtr, now, id)
	if err != nil {
		return false, fmt.Errorf("stop wakeup %d: %w", id, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 2. Gateways ---

func (r *WorkerRepo) ListGatewaysToWatch(ctx context.Context, horizon, since time.Time) ([]ports.WorkerGatewayRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT g.id, g.thread_id, g.name, g.agent_id,
		       g.created_at, g.expires_at, g.activated_at,
		       t.state, t.owner_user_id, t.team_id
		FROM gateways g
		JOIN threads t ON t.id = g.thread_id
		WHERE g.revoked_at IS NULL
		  AND t.state = 'open'
		  AND g.expires_at <= $1
		  AND g.expires_at >= $2
		ORDER BY g.expires_at ASC, g.id ASC
	`, horizon, since)
	if err != nil {
		return nil, fmt.Errorf("list gateways to watch: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerGatewayRow
	for rows.Next() {
		var g ports.WorkerGatewayRow
		if err := rows.Scan(
			&g.ID, &g.ThreadID, &g.Name, &g.AgentID,
			&g.CreatedAt, &g.ExpiresAt, &g.ActivatedAt,
			&g.ThreadState, &g.ThreadOwnerID, &g.ThreadTeamID,
		); err != nil {
			return nil, fmt.Errorf("scan gateway row: %w", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) GatewayNoticeAlreadyPosted(ctx context.Context, threadID, gatewayID int64, stage string, deadline time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages
			WHERE thread_id = $1
			  AND kind = 'system'
			  AND event_data->>'by' = 'gateway'
			  AND event_data->>'gateway' = $2
			  AND event_data->>'stage' = $3
			  AND event_data->>'deadline' = $4
		)
	`, threadID, strconv.FormatInt(gatewayID, 10), stage, deadline.UTC().Format(time.RFC3339)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check gateway notice posted: %w", err)
	}
	return exists, nil
}

// --- 3. Secrets ---

func (r *WorkerRepo) ListPendingSecrets(ctx context.Context) ([]ports.WorkerSecretCandidate, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.message_id, s.thread_id, s.expires_at,
		       (m.deleted_at IS NOT NULL) AS message_deleted,
		       COUNT(sr.session_id) AS total_count,
		       COUNT(sr.session_id) FILTER (WHERE sr.received_at IS NOT NULL) AS received_count,
		       COUNT(sr.session_id) FILTER (WHERE sr.received_at IS NULL AND sess.ended_at IS NULL) AS open_pending
		FROM secrets s
		JOIN messages m ON m.id = s.message_id
		LEFT JOIN secret_recipients sr ON sr.secret_id = s.id
		LEFT JOIN sessions sess ON sess.id = sr.session_id
		WHERE s.erased_at IS NULL
		GROUP BY s.id, m.deleted_at
		ORDER BY s.expires_at ASC, s.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list pending secrets: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerSecretCandidate
	for rows.Next() {
		var c ports.WorkerSecretCandidate
		if err := rows.Scan(
			&c.ID, &c.MessageID, &c.ThreadID, &c.ExpiresAt,
			&c.MessageDeleted, &c.TotalCount, &c.ReceivedCount, &c.OpenPending,
		); err != nil {
			return nil, fmt.Errorf("scan pending secret: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) EraseSecret(ctx context.Context, secretID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE secrets
		SET erased_at = $1, erased_reason = $2
		WHERE id = $3 AND erased_at IS NULL
	`, now, reason, secretID)
	if err != nil {
		return false, fmt.Errorf("mark secret %d erased: %w", secretID, err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID); err != nil {
		return false, fmt.Errorf("delete secret_plaintexts %d: %w", secretID, err)
	}
	return true, nil
}

// --- 4. Credit Failover ---

func (r *WorkerRepo) ListToolAccountOwners(ctx context.Context) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `SELECT DISTINCT owner_user_id FROM tool_accounts ORDER BY owner_user_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list tool account owners: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, fmt.Errorf("scan owner id: %w", err)
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) GetOwnerAutoSwitchOnUnavailable(ctx context.Context, ownerUserID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var enabled bool
	err := q.QueryRow(ctx, `SELECT auto_switch_on_unavailable FROM users WHERE id = $1`, ownerUserID).Scan(&enabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("get auto_switch_on_unavailable for user %d: %w", ownerUserID, err)
	}
	return enabled, nil
}

func (r *WorkerRepo) GetOwnerWakeupsPaused(ctx context.Context, ownerUserID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paused bool
	err := q.QueryRow(ctx, `SELECT wakeups_paused FROM users WHERE id = $1`, ownerUserID).Scan(&paused)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DefaultWakeupsPaused, nil
		}
		return false, fmt.Errorf("get wakeups_paused for user %d: %w", ownerUserID, err)
	}
	return paused, nil
}

func (r *WorkerRepo) ListOwnerToolAccounts(ctx context.Context, ownerUserID int64) ([]domain.ToolAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT ta.id, ta.owner_user_id, ta.provider, ta.label, ta.type,
		       ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''),
		       ta.capabilities, ta.key, ta.created_at,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
		       CASE WHEN tas.state = 'confirmed' AND tas.switches_sessions THEN tas.decided_at END,
		       CASE tazdr.state WHEN 'confirmed' THEN 'yes' WHEN 'excluded' THEN 'no' ELSE '' END,
		       COALESCE(tasup.state = 'confirmed', FALSE) AS supervised,
		       COALESCE(taap.state, '') AS auto_pick_state,
		       COALESCE(lw.weight, 'normal')
		FROM tool_accounts ta
		LEFT JOIN launch_weights lw
		       ON lw.owner_user_id = ta.owner_user_id AND lw.provider = lower(ta.provider)
		LEFT JOIN tool_account_choices tac
		       ON tac.tool_account_id = ta.id AND tac.kind = 'manual_only'
		LEFT JOIN tool_account_choices tas
		       ON tas.tool_account_id = ta.id AND tas.kind = 'suspended'
		LEFT JOIN tool_account_choices tazdr
		       ON tazdr.tool_account_id = ta.id AND tazdr.kind = 'zdr'
		LEFT JOIN tool_account_choices tasup
		       ON tasup.tool_account_id = ta.id AND tasup.kind = 'supervised'
		LEFT JOIN tool_account_choices taap
		       ON taap.tool_account_id = ta.id AND taap.kind = 'auto_pick'
		WHERE ta.owner_user_id = $1
		ORDER BY ta.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner tool accounts: %w", err)
	}
	defer rows.Close()
	var out []domain.ToolAccount
	for rows.Next() {
		var (
			a                   domain.ToolAccount
			billingTier         string
			billingTierOverride string
			autoPickState       string
		)
		if err := rows.Scan(
			&a.ID, &a.OwnerUserID, &a.Provider, &a.Label, &a.Type,
			&billingTier, &billingTierOverride, &a.BillingTierOverrideAt, &a.PreferredTool,
			&a.Capabilities, &a.Key, &a.CreatedAt, &a.ManualOnly, &a.Suspended,
			&a.SwitchesSessionsSince, &a.ZDR, &a.Supervised, &autoPickState, &a.Weight,
		); err != nil {
			return nil, fmt.Errorf("scan tool account: %w", err)
		}
		a.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), a.Type)
		a.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(billingTierOverride)))
		a.AutoPick = domain.EffectiveAutoPick(autoPickState, domain.EffectiveAccountBillingTier(a))
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ListOwnerQuotas(ctx context.Context, ownerUserID int64) ([]domain.QuotaWindow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT q.id, q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, COALESCE(q.machine, '')
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1
		ORDER BY q.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner quotas: %w", err)
	}
	defer rows.Close()
	var out []domain.QuotaWindow
	for rows.Next() {
		var w domain.QuotaWindow
		if err := rows.Scan(
			&w.ID, &w.ToolAccountID, &w.Scope, &w.WindowName, &w.Utilization,
			&w.ResetsAt, &w.MeasuredAt, &w.Source, &w.Reliability, &w.Machine,
		); err != nil {
			return nil, fmt.Errorf("scan quota window: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ListOwnerInstallations(ctx context.Context, ownerUserID int64) ([]domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, COALESCE(i.version, ''),
		       i.tool_account_id, i.capabilities, i.measured_at,
		       COALESCE(i.tested_min_version, ''), COALESCE(i.tested_max_version, ''),
		       i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY i.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner installations: %w", err)
	}
	defer rows.Close()
	var out []domain.Installation
	for rows.Next() {
		var inst domain.Installation
		if err := rows.Scan(
			&inst.ID, &inst.MachineID, &inst.MachineName, &inst.Tool, &inst.Version,
			&inst.ToolAccountID, &inst.Capabilities, &inst.MeasuredAt,
			&inst.TestedMinVersion, &inst.TestedMaxVersion, &inst.CompatStatus,
		); err != nil {
			return nil, fmt.Errorf("scan installation: %w", err)
		}
		out = append(out, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installations: %w", err)
	}
	shared := domain.ShareSubscriptionModels(out)
	if err := NewOrchestrationRepo(r.pool).hydrateInstallationAccounts(ctx, shared); err != nil {
		return nil, err
	}
	return shared, nil
}

func (r *WorkerRepo) ListOpenSessionsForArbitration(ctx context.Context, ownerUserID int64) ([]domain.ArbitrationSession, error) {
	return NewOrchestrationRepo(r.pool).ListOpenSessionsForArbitration(ctx, ownerUserID)
}

func (r *WorkerRepo) ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error) {
	return NewOrchestrationRepo(r.pool).ListUserLevelOverrides(ctx, ownerUserID)
}

// ListRecentProviderLaunchOutcomes returns finished launch actions for an owner
// since a timestamp so the domain can detect providers suffering repeated launch
// failures. Emergency-switch launches are excluded so they cannot feed back into
// the repeated-failure trigger or the relay circuit breaker (#342).
func (r *WorkerRepo) ListRecentProviderLaunchOutcomes(
	ctx context.Context,
	ownerUserID int64,
	since time.Time,
) ([]domain.ProviderLaunchOutcome, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT COALESCE(NULLIF(lower(ta.provider), ''), ''),
		       COALESCE(i.tool, ''),
		       COALESCE(a.parameters->>'tool', ''),
		       a.state,
		       a.result,
		       COALESCE(a.finished_at, a.requested_at)
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines m ON m.id = i.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = COALESCE(a.target_tool_account_id, i.tool_account_id)
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.state IN ('done', 'failed')
		  AND COALESCE(a.finished_at, a.requested_at) >= $2
		  AND COALESCE(a.parameters->>'credit_switch', '') <> 'true'
		  AND (
		      (m.owner_user_id = $1 AND m.retired_at IS NULL)
		      OR ta.owner_user_id = $1
		  )
		ORDER BY COALESCE(a.finished_at, a.requested_at) DESC, a.id DESC
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list recent provider launch outcomes for user %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	var out []domain.ProviderLaunchOutcome
	for rows.Next() {
		var (
			provider   string
			instTool   string
			paramTool  string
			state      string
			result     []byte
			finishedAt time.Time
		)
		if err := rows.Scan(&provider, &instTool, &paramTool, &state, &result, &finishedAt); err != nil {
			return nil, fmt.Errorf("scan provider launch outcome: %w", err)
		}
		if provider == "" {
			provider = domain.ToolProvider(instTool)
		}
		if provider == "" {
			provider = domain.ToolProvider(paramTool)
		}
		if provider == "" {
			continue
		}
		succeeded := state == domain.ActionStateDone && !domain.LaunchCompletedWithoutSession(state, result)
		out = append(out, domain.ProviderLaunchOutcome{
			Provider:   provider,
			Succeeded:  succeeded,
			FinishedAt: finishedAt,
		})
	}
	return out, rows.Err()
}

// ListRecentCreditSwitches returns non-abandoned automatic credit switches for
// ownerUserID requested after since, with each switch's resolved target provider.
func (r *WorkerRepo) ListRecentCreditSwitches(ctx context.Context, ownerUserID int64, since time.Time) ([]domain.RecentCreditSwitch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT COALESCE(lower(ta.provider), ''),
		       COALESCE(inst.tool, ''),
		       COALESCE(h.parameters->>'tool', ''),
		       h.requested_at
		FROM handoffs h
		LEFT JOIN actions act ON act.id = h.action_id
		LEFT JOIN installations inst ON inst.id = act.target_installation_id
		LEFT JOIN tool_accounts ta ON ta.id = COALESCE(act.target_tool_account_id, inst.tool_account_id)
		WHERE h.owner_user_id = $1
		  AND h.trigger_kind = 'auto'
		  AND h.state <> 'abandoned'
		  AND h.parameters->>'credit_switch' = 'true'
		  AND h.requested_at > $2
		ORDER BY h.requested_at DESC
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list recent credit switches: %w", err)
	}
	defer rows.Close()

	var out []domain.RecentCreditSwitch
	for rows.Next() {
		var (
			provider    string
			instTool    string
			paramTool   string
			requestedAt time.Time
		)
		if err := rows.Scan(&provider, &instTool, &paramTool, &requestedAt); err != nil {
			return nil, fmt.Errorf("scan recent credit switch: %w", err)
		}
		if provider == "" {
			provider = domain.ToolProvider(instTool)
		}
		if provider == "" {
			provider = domain.ToolProvider(paramTool)
		}
		if provider == "" {
			continue
		}
		out = append(out, domain.RecentCreditSwitch{
			TargetProvider: provider,
			SwitchedAt:     requestedAt.UTC(),
		})
	}
	return out, rows.Err()
}

// CreditPauseNoticeAlreadyPosted reports whether a credit-pause system message
// for (threadID, provider, resetCycle) has already been inserted in messages.
func (r *WorkerRepo) CreditPauseNoticeAlreadyPosted(ctx context.Context, threadID int64, provider, resetCycle string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages
			WHERE thread_id = $1
			  AND kind = 'system'
			  AND deleted_at IS NULL
			  AND event = 'invited'
			  AND event_data->>'by' = 'credit_exhausted'
			  AND lower(COALESCE(event_data->>'provider', '')) = $2
			  AND event_data->>'reset_cycle' = $3
		)
	`, threadID, strings.ToLower(strings.TrimSpace(provider)), resetCycle).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check credit pause notice posted: %w", err)
	}
	return exists, nil
}

func (r *WorkerRepo) ListOpenCreditSessions(ctx context.Context, ownerUserID int64) ([]ports.WorkerCreditSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH RECURSIVE switched AS (
		    SELECT h.successor_session_id AS id
		    FROM handoffs h
		    WHERE h.successor_session_id IS NOT NULL
		      AND h.parameters->>'credit_switch' = 'true'
		    UNION
		    SELECT h.successor_session_id
		    FROM handoffs h
		    JOIN switched sw ON sw.id = h.session_id
		    WHERE h.successor_session_id IS NOT NULL
		)
		SELECT s.id, a.id, a.name, a.agent_type, m.id, m.name, m.owner_user_id,
		       s.code, COALESCE(s.role, ''), s.adapter, COALESCE(s.model, ''), COALESCE(s.reasoning, ''),
		       COALESCE(a.repo, ''), COALESCE(s.cwd, ''), COALESCE(s.session_key, ''),
		       s.started_at, s.auto_successor_excluded,
		       own.at, waiting.since, waiting.thread_ids,
		       h.id, COALESCE(h.state, ''),
		       EXISTS (
		           SELECT 1 FROM handoffs hd
		           WHERE hd.session_id = s.id AND hd.state = 'done'
		       ),
		       s.id IN (SELECT id FROM switched),
		       EXISTS (
		           SELECT 1 FROM actions ta
		           WHERE ta.target_session_id = s.id
		             AND ta.type IN ('agora/session.terminate', 'terminate')
		             AND ta.state IN ('requested', 'in_progress')
		       ),
		       (SELECT COUNT(*)::int FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       (SELECT MAX(ha.abandoned_at) FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       (SELECT MAX(hg.requested_at) FROM handoffs hg
		        WHERE hg.trigger_kind = 'auto'),
		       EXISTS (
		           SELECT 1
		           FROM thread_participants tp1
		           JOIN threads t ON t.id = tp1.thread_id
		           JOIN thread_participants tp2 ON tp2.thread_id = t.id
		           JOIN agents ah ON ah.id = tp2.agent_id
		           WHERE tp1.session_id = s.id
		             AND t.state = 'open'
		             AND ah.agent_type = 'human'
		       ),
		       EXISTS (
		           SELECT 1 FROM actions la
		           WHERE la.target_session_id = s.id
		             AND la.type IN ('agora/host.session.spawn', 'launch')
		       ),
		       (SELECT la.origin_thread_id FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1),
		       COALESCE((SELECT la.parameters->>'brief' FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1), '')
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN handoffs h ON h.session_id = s.id AND h.state IN ('handoff_note', 'launch')
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS at
		    FROM messages msg
		    WHERE msg.author_session = s.id
		      AND msg.deleted_at IS NULL
		      AND msg.kind <> 'system'
		) own ON TRUE
		LEFT JOIN LATERAL (
		    SELECT MAX(msg.created_at) AS since,
		           ARRAY_AGG(DISTINCT msg.thread_id) FILTER (WHERE tp.session_id = s.id) AS thread_ids
		    FROM thread_participants tp
		    JOIN threads t ON t.id = tp.thread_id
		    JOIN messages msg ON msg.thread_id = t.id
		    WHERE tp.agent_id = a.id
		      AND (tp.session_id IS NULL OR tp.session_id = s.id)
		      AND t.state = 'open'
		      AND msg.created_at > COALESCE(own.at, s.started_at)
		      AND msg.deleted_at IS NULL
		      AND (msg.kind <> 'system' OR msg.event = 'wake')
		      AND (msg.author_session IS NULL OR msg.author_session <> s.id)
		) waiting ON TRUE
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		ORDER BY s.id DESC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list open credit sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerCreditSession
	for rows.Next() {
		var cs ports.WorkerCreditSession
		if err := rows.Scan(
			&cs.SessionID, &cs.AgentID, &cs.AgentName, &cs.AgentType,
			&cs.MachineID, &cs.MachineName, &cs.OwnerUserID,
			&cs.Code, &cs.Role, &cs.Adapter, &cs.Model, &cs.Reasoning,
			&cs.Repo, &cs.CWD, &cs.SessionKey,
			&cs.StartedAt, &cs.AutoSuccessorExcluded,
			&cs.LastOwnMessageAt, &cs.WaitingSince, &cs.WaitingThreadIDs,
			&cs.ActiveHandoffID, &cs.ActiveHandoffState,
			&cs.AlreadyRelayed, &cs.CreditSwitchedLineage, &cs.HasPendingTerminate,
			&cs.AbandonedAutoCount, &cs.LastAbandonedAt, &cs.LastGlobalAutoAt,
			&cs.HasHumanThread,
			&cs.LaunchedByAgora, &cs.LaunchOriginThreadID, &cs.LaunchBrief,
		); err != nil {
			return nil, fmt.Errorf("scan credit session: %w", err)
		}
		cs.HasActiveHandoff = cs.ActiveHandoffID != nil
		out = append(out, cs)
	}
	return out, rows.Err()
}

// ListHeldMessages dates, per open session of an owner, the latest message or wake-up
// since a date that was not delivered to it, with the threads it is in where one is held.
func (r *WorkerRepo) ListHeldMessages(ctx context.Context, ownerUserID int64, since time.Time) (map[int64]ports.WorkerHeldMessages, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, MAX(msg.created_at),
		       ARRAY_AGG(DISTINCT msg.thread_id) FILTER (WHERE tp.session_id = s.id)
		FROM messages msg
		JOIN thread_participants tp ON tp.thread_id = msg.thread_id AND msg.id > tp.reads_from
		JOIN sessions s ON s.agent_id = tp.agent_id
		               AND (tp.session_id IS NULL OR tp.session_id = s.id)
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		  AND msg.created_at > $2
		  AND msg.created_at > s.started_at
		  AND msg.deleted_at IS NULL
		  AND msg.archived_at IS NULL
		  AND (msg.kind <> 'system' OR msg.event = 'wake')
		  AND COALESCE(msg.author_session, 0) <> s.id
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_receipts tr
		      WHERE tr.session_id = s.id
		        AND tr.thread_id = msg.thread_id
		        AND tr.received_upto >= msg.id
		  )
		GROUP BY s.id
	`, ownerUserID, since)
	if err != nil {
		return nil, fmt.Errorf("list held messages: %w", err)
	}
	defer rows.Close()
	out := make(map[int64]ports.WorkerHeldMessages)
	for rows.Next() {
		var (
			id   int64
			held ports.WorkerHeldMessages
		)
		if err := rows.Scan(&id, &held.Since, &held.ThreadIDs); err != nil {
			return nil, fmt.Errorf("scan held messages: %w", err)
		}
		out[id] = held
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, machine_id, kind, key, state, decided_at, decided_by
		FROM inventory_choices
		WHERE machine_id = $1
		ORDER BY kind ASC, key ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list inventory choices for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	out := make([]domain.InventoryChoice, 0)
	for rows.Next() {
		var c domain.InventoryChoice
		if err := rows.Scan(&c.ID, &c.MachineID, &c.Kind, &c.Key, &c.State, &c.DecidedAt, &c.DecidedBy); err != nil {
			return nil, fmt.Errorf("scan inventory choice: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) CreateAutoHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paramsArg any
	if len(h.Parameters) > 0 {
		paramsArg = h.Parameters
	}
	var notePtr *string
	if h.HandoffNote != "" {
		notePtr = &h.HandoffNote
	}
	var reasonPtr *string
	if h.Reason != "" {
		reasonPtr = &h.Reason
	}
	var reqNamePtr *string
	if h.RequesterName != "" {
		reqNamePtr = &h.RequesterName
	}

	err := q.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state,
			requester_kind, requester_agent_id, requester_session_id,
			requester_handle, requester_name, owner_user_id,
			parameters, handoff_note, action_id, reason,
			requested_at, due_at, deposited_at, trigger_kind
		) VALUES (
			$1, $2, $3,
			$4, $5, $6,
			$7, $8, $9,
			$10, $11, $12, $13,
			$14, $15, $16, $17
		)
		RETURNING id
	`,
		h.SessionID, h.AgentID, h.State,
		h.RequesterKind, h.RequesterAgentID, h.RequesterSessionID,
		h.RequesterHandle, reqNamePtr, h.OwnerUserID,
		paramsArg, notePtr, h.ActionID, reasonPtr,
		h.RequestedAt, h.DueAt, h.DepositedAt, h.TriggerKind,
	).Scan(&h.ID)
	if err != nil {
		return domain.Handoff{}, fmt.Errorf("create auto handoff: %w", err)
	}
	return h, nil
}

func (r *WorkerRepo) UpdateHandoffRescueLaunch(ctx context.Context, handoffID int64, note string, actionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	dueAt := now.Add(15 * time.Minute)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'launch',
		    handoff_note = $1,
		    action_id = $2,
		    deposited_at = $3,
		    due_at = $4,
		    parameters = COALESCE(parameters, '{}'::jsonb) || '{"credit_switch": true}'::jsonb
		WHERE id = $5 AND state = 'handoff_note'
	`, note, actionID, now, dueAt, handoffID)
	if err != nil {
		return false, fmt.Errorf("update handoff %d rescue launch: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) CreateWorkerAction(ctx context.Context, a domain.Action) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var paramsArg any
	if len(a.Parameters) > 0 {
		paramsArg = a.Parameters
	}
	depth := a.Depth
	if depth < 1 {
		depth = 1
	}
	state := a.State
	if state == "" {
		state = domain.ActionStateRequested
	}
	err := q.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, target_installation_id, target_tool_account_id,
			requester_kind, requester_agent_id, requester_session_id, requester_handle,
			origin_thread_id, parent_action_id, depth, state, parameters, requested_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id
	`,
		a.Type, a.TargetSessionID, a.TargetInstallationID, a.TargetToolAccountID,
		a.RequesterKind, a.RequesterAgentID, a.RequesterSessionID, a.RequesterHandle,
		a.OriginThreadID, a.ParentActionID, depth, state, paramsArg, a.RequestedAt,
	).Scan(&a.ID)
	if err != nil {
		return domain.Action{}, fmt.Errorf("create worker action: %w", err)
	}
	a.Depth = depth
	a.State = state
	return a, nil
}

func (r *WorkerRepo) FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		       a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		       a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		       a.requested_at, a.finished_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND NOT (
		      a.result IS NOT NULL
		      AND length(btrim(COALESCE(a.result->>'session_id', ''))) > 0
		      AND btrim(a.result->>'session_id') <> ($1::bigint)::text
		  )
		  AND (
		      btrim(COALESCE(a.result->>'session_id', '')) = ($1::bigint)::text
		      OR (
		          length(btrim($3::text)) > 0
		          AND (
		              btrim(COALESCE(a.result->>'session_key', '')) = btrim($3::text)
		              OR btrim(COALESCE(a.parameters->>'session_key', '')) = btrim($3::text)
		          )
		          AND (
		              i.machine_id = $2::bigint
		              OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id') ~ '^[0-9]+$' AND (a.parameters->>'machine_id')::bigint = $2::bigint)
		          )
		      )
		      OR (
		          a.target_session_id = $1::bigint
		          AND length(btrim(COALESCE(a.result->>'session_id', ''))) = 0
		      )
		  )
		ORDER BY CASE
		    WHEN btrim(COALESCE(a.result->>'session_id', '')) = ($1::bigint)::text THEN 0
		    WHEN length(btrim($3::text)) > 0 AND (
		        btrim(COALESCE(a.result->>'session_key', '')) = btrim($3::text)
		        OR btrim(COALESCE(a.parameters->>'session_key', '')) = btrim($3::text)
		    ) THEN 1
		    ELSE 2
		END, a.id DESC
		LIMIT 1
	`, sessionID, machineID, strings.TrimSpace(sessionKey)).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("find spawn action for session %d: %w", sessionID, err)
	}
	return out, nil
}

// --- 5. End-Without-Thread ---

func (r *WorkerRepo) ListThreadlessSessions(ctx context.Context) ([]ports.WorkerThreadlessSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, a.id, a.name, m.id, m.name, s.code, COALESCE(s.role, ''),
		       s.adapter, a.agent_type, COALESCE(s.session_key, ''),
		       s.pid, COALESCE(s.cwd, ''), s.without_thread_warned_at,
		       GREATEST(
		           (SELECT MAX(msg.created_at)
		            FROM messages msg
		            WHERE msg.author_session = s.id
		              AND msg.deleted_at IS NULL
		              AND msg.kind <> 'system'),
		           (SELECT sm.measured_for
		            FROM session_metrics sm
		            WHERE sm.session_id = s.id),
		           s.started_at
		       ),
		       s.started_at,
		       (SELECT la.origin_thread_id FROM actions la
		        WHERE la.target_session_id = s.id
		          AND la.type IN ('agora/host.session.spawn', 'launch')
		        ORDER BY la.id DESC LIMIT 1),
		       EXISTS (
		           SELECT 1 FROM actions ta
		           WHERE ta.target_session_id = s.id
		             AND ta.type IN ('agora/session.terminate', 'terminate')
		             AND ta.state IN ('requested', 'in_progress')
		       ),
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id
		             AND h.state IN ('handoff_note', 'launch')
		       ),
		       EXISTS (
		           SELECT 1 FROM availabilities av
		           WHERE av.liaison_session_id = s.id
		             AND av.revoked_at IS NULL
		       )
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND a.agent_type <> 'human'
		  AND m.retired_at IS NULL
		  AND EXISTS (
		      SELECT 1 FROM actions la
		      WHERE la.target_session_id = s.id
		        AND la.type IN ('agora/host.session.spawn', 'launch')
		  )
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.session_id = s.id
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id AND t.state = 'open'
		  )
		ORDER BY s.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list threadless sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerThreadlessSession
	for rows.Next() {
		var ts ports.WorkerThreadlessSession
		if err := rows.Scan(
			&ts.SessionID, &ts.AgentID, &ts.AgentName, &ts.MachineID, &ts.MachineName,
			&ts.Code, &ts.Role, &ts.Adapter, &ts.AgentType, &ts.SessionKey,
			&ts.PID, &ts.CWD, &ts.WithoutThreadWarnedAt, &ts.LastActivityAt,
			&ts.StartedAt, &ts.LaunchOriginThreadID,
			&ts.HasOpenTerminate, &ts.HasActiveHandoff, &ts.IsLiaison,
		); err != nil {
			return nil, fmt.Errorf("scan threadless session: %w", err)
		}
		out = append(out, ts)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) SetSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET without_thread_warned_at = $2
		WHERE id = $1 AND without_thread_warned_at IS NULL
	`, sessionID, now)
	if err != nil {
		return false, fmt.Errorf("set without_thread_warned_at for session %d: %w", sessionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) ClearSessionWithoutThreadWarnedAt(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET without_thread_warned_at = NULL
		WHERE id = $1 AND without_thread_warned_at IS NOT NULL
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear without_thread_warned_at for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *WorkerRepo) ClearWithoutThreadWarnedForActiveThreadSessions(ctx context.Context) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions s
		SET without_thread_warned_at = NULL
		WHERE s.ended_at IS NULL
		  AND s.without_thread_warned_at IS NOT NULL
		  AND EXISTS (
		      SELECT 1
		      FROM thread_participants tp
		      JOIN threads t ON t.id = tp.thread_id
		      WHERE tp.session_id = s.id AND t.state = 'open'
		  )
	`)
	if err != nil {
		return fmt.Errorf("clear without_thread_warned_at for active thread sessions: %w", err)
	}
	return nil
}

// --- 6. Silent Launches ---

func (r *WorkerRepo) ListSilentLaunches(ctx context.Context, olderThan, newerThan time.Time) ([]ports.WorkerSilentLaunch, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.origin_thread_id, COALESCE(m.name, '?'), a.parameters, a.finished_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines m ON m.id = i.machine_id
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.state = 'done'
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND a.finished_at IS NOT NULL
		  AND a.finished_at <= $1
		  AND a.finished_at >= $2
		  AND COALESCE((a.result->>'silent_reported')::boolean, FALSE) = FALSE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM sessions s
		      JOIN agents ag ON ag.id = s.agent_id
		      WHERE NULLIF(COALESCE(a.result->>'session_key', ''), '') IS NOT NULL
		        AND s.session_key = a.result->>'session_key'
		        AND (
		            (i.machine_id IS NOT NULL AND ag.machine_id = i.machine_id)
		            OR (a.parameters ? 'machine_id' AND ag.machine_id = (a.parameters->>'machine_id')::bigint)
		        )
		  )
		ORDER BY a.id ASC
	`, olderThan, newerThan)
	if err != nil {
		return nil, fmt.Errorf("list silent launches: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerSilentLaunch
	for rows.Next() {
		var sl ports.WorkerSilentLaunch
		if err := rows.Scan(&sl.ActionID, &sl.OriginThreadID, &sl.MachineName, &sl.Parameters, &sl.FinishedAt); err != nil {
			return nil, fmt.Errorf("scan silent launch: %w", err)
		}
		out = append(out, sl)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) MarkSilentLaunchReported(ctx context.Context, actionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	patch, _ := json.Marshal(map[string]any{
		"silent_reported":    true,
		"silent_reported_at": now.UTC().Format(time.RFC3339),
	})
	tag, err := q.Exec(ctx, `
		UPDATE actions a
		SET result = COALESCE(a.result, '{}'::jsonb) || $1::jsonb
		WHERE a.id = $2
		  AND a.state = 'done'
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND COALESCE((a.result->>'silent_reported')::boolean, FALSE) = FALSE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM sessions s
		      JOIN agents ag ON ag.id = s.agent_id
		      LEFT JOIN installations i ON i.id = a.target_installation_id
		      WHERE NULLIF(COALESCE(a.result->>'session_key', ''), '') IS NOT NULL
		        AND s.session_key = a.result->>'session_key'
		        AND (
		            (i.machine_id IS NOT NULL AND ag.machine_id = i.machine_id)
		            OR (a.parameters ? 'machine_id' AND ag.machine_id = (a.parameters->>'machine_id')::bigint)
		        )
		  )
	`, patch, actionID)
	if err != nil {
		return false, fmt.Errorf("mark silent launch %d reported: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 7. Deck Reading Filings ---

// DoneSessionChain follows completed handoffs from a session to its successors.
func (r *WorkerRepo) DoneSessionChain(ctx context.Context, sessionID int64) ([]domain.SessionChainLink, error) {
	return doneSessionChain(ctx, QuerierFromContext(ctx, r.pool), sessionID)
}

func (r *WorkerRepo) ListPendingFilings(ctx context.Context, olderThan time.Time) ([]ports.WorkerPendingFiling, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT dr.user_id, u.display_name, d.id, d.title, d.audience,
		       d.created_session, d.thread_id, t.subject, t.state,
		       dr.filed_at, COALESCE(dr.filed_comment, '')
		FROM deck_reads dr
		JOIN users u ON u.id = dr.user_id
		JOIN decks d ON d.id = dr.deck_id
		JOIN threads t ON t.id = d.thread_id
		WHERE dr.filed_at IS NOT NULL
		  AND dr.signalled_at IS NULL
		  AND dr.filed_at <= $1
		ORDER BY dr.user_id ASC, d.created_session ASC, d.thread_id ASC, dr.filed_at ASC
	`, olderThan)
	if err != nil {
		return nil, fmt.Errorf("list pending filings: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingFiling
	for rows.Next() {
		var f ports.WorkerPendingFiling
		if err := rows.Scan(
			&f.UserID, &f.UserName, &f.DeckID, &f.DeckTitle, &f.DeckAudience,
			&f.CreatedSession, &f.ThreadID, &f.ThreadSubject, &f.ThreadState,
			&f.FiledAt, &f.FiledComment,
		); err != nil {
			return nil, fmt.Errorf("scan pending filing: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) MarkFilingsSignalled(ctx context.Context, userID int64, deckIDs []int64, now time.Time) error {
	if len(deckIDs) == 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE deck_reads
		SET signalled_at = $1
		WHERE user_id = $2
		  AND deck_id = ANY($3)
		  AND signalled_at IS NULL
	`, now, userID, deckIDs)
	if err != nil {
		return fmt.Errorf("mark filings signalled: %w", err)
	}
	return nil
}

// --- 8. Sweeper: Thread Freshness ---

func (r *WorkerRepo) ListThreadsDueForColdClose(ctx context.Context, cutoff time.Time) ([]ports.WorkerFreshnessThread, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT t.id, t.state, t.owner_user_id, t.team_id, t.last_activity_at, t.closed_at
		FROM threads t
		WHERE t.state = 'open'
		  AND t.last_activity_at <= $1
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages q
		      JOIN request_statuses rs ON rs.message_id = q.id
		      JOIN agents g ON g.id = rs.agent_id
		      WHERE q.thread_id = t.id
		        AND q.kind = 'request'
		        AND q.deleted_at IS NULL
		        AND q.withdrawn_at IS NULL
		        AND rs.done_at IS NULL
		        AND g.agent_type IN ('human', 'humain')
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages m
		      JOIN announcements an ON an.message_id = m.id
		      WHERE m.thread_id = t.id
		        AND m.deleted_at IS NULL
		        AND m.withdrawn_at IS NULL
		        AND NOT EXISTS (
		            SELECT 1
		            FROM announcement_takes tk
		            WHERE tk.message_id = m.id
		              AND tk.released_at IS NULL
		        )
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
		ORDER BY t.last_activity_at ASC, t.id ASC
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list threads due for cold close: %w", err)
	}
	defer rows.Close()
	return scanFreshnessThreads(rows)
}

func (r *WorkerRepo) ColdCloseThread(ctx context.Context, threadID int64, cutoff, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE threads t
		SET state = 'closed',
		    closed_at = $1,
		    closed_reason = 'cold'
		WHERE t.id = $2
		  AND t.state = 'open'
		  AND t.last_activity_at <= $3
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages q
		      JOIN request_statuses rs ON rs.message_id = q.id
		      JOIN agents g ON g.id = rs.agent_id
		      WHERE q.thread_id = t.id
		        AND q.kind = 'request'
		        AND q.deleted_at IS NULL
		        AND q.withdrawn_at IS NULL
		        AND rs.done_at IS NULL
		        AND g.agent_type IN ('human', 'humain')
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM messages m
		      JOIN announcements an ON an.message_id = m.id
		      WHERE m.thread_id = t.id
		        AND m.deleted_at IS NULL
		        AND m.withdrawn_at IS NULL
		        AND NOT EXISTS (
		            SELECT 1
		            FROM announcement_takes tk
		            WHERE tk.message_id = m.id
		              AND tk.released_at IS NULL
		        )
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
	`, now, threadID, cutoff)
	if err != nil {
		return false, fmt.Errorf("cold close thread %d: %w", threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) ListThreadsDueForArchive(ctx context.Context, cutoff time.Time) ([]ports.WorkerFreshnessThread, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT t.id, t.state, t.owner_user_id, t.team_id, t.last_activity_at, t.closed_at
		FROM threads t
		WHERE t.state = 'closed'
		  AND t.closed_at IS NOT NULL
		  AND t.closed_at <= $1
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
		ORDER BY t.closed_at ASC, t.id ASC
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list threads due for archive: %w", err)
	}
	defer rows.Close()
	return scanFreshnessThreads(rows)
}

func (r *WorkerRepo) ArchiveThread(ctx context.Context, threadID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE threads t
		SET state = 'archived',
		    archived_at = $1
		WHERE t.id = $2
		  AND t.state = 'closed'
		  AND NOT EXISTS (
		      SELECT 1
		      FROM wakeups w
		      WHERE w.thread_id = t.id
		        AND w.state IN ('active', 'scheduled')
		  )
	`, now, threadID)
	if err != nil {
		return false, fmt.Errorf("archive thread %d: %w", threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func scanFreshnessThreads(rows pgx.Rows) ([]ports.WorkerFreshnessThread, error) {
	var out []ports.WorkerFreshnessThread
	for rows.Next() {
		var t ports.WorkerFreshnessThread
		if err := rows.Scan(&t.ID, &t.State, &t.OwnerUserID, &t.TeamID, &t.LastActivityAt, &t.ClosedAt); err != nil {
			return nil, fmt.Errorf("scan freshness thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- 9. Sweeper: Idle Sessions ---

func (r *WorkerRepo) ExpireIdleSessions(
	ctx context.Context,
	defaultCutoff time.Time,
	byAdapter map[string]time.Time,
	now time.Time,
) ([]ports.WorkerExpiredSession, error) {
	q := QuerierFromContext(ctx, r.pool)

	// Load candidate open sessions whose last_seen_at is older than the most
	// recent possible cutoff (default or any per-adapter override), then apply
	// exact per-adapter cutoff comparison in Go before updating.
	maxCutoff := defaultCutoff
	for _, c := range byAdapter {
		if c.After(maxCutoff) {
			maxCutoff = c
		}
	}

	rows, err := q.Query(ctx, `
		SELECT s.id, a.id, a.name, m.name, s.code, COALESCE(s.role, ''), s.adapter, s.last_seen_at
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND s.last_seen_at <= $1
		ORDER BY s.id ASC
	`, maxCutoff)
	if err != nil {
		return nil, fmt.Errorf("query idle sessions: %w", err)
	}

	type candidate struct {
		sess       ports.WorkerExpiredSession
		adapter    string
		lastSeenAt time.Time
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(
			&c.sess.SessionID, &c.sess.AgentID, &c.sess.AgentName,
			&c.sess.MachineName, &c.sess.Code, &c.sess.Role,
			&c.adapter, &c.lastSeenAt,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan idle session: %w", err)
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var expired []ports.WorkerExpiredSession
	for _, c := range cands {
		cutoff := defaultCutoff
		if custom, ok := byAdapter[c.adapter]; ok {
			cutoff = custom
		}
		if c.lastSeenAt.After(cutoff) {
			continue
		}
		tag, err := q.Exec(ctx, `
			UPDATE sessions
			SET ended_at = $1, end_reason = 'expired'
			WHERE id = $2 AND ended_at IS NULL
		`, now, c.sess.SessionID)
		if err != nil {
			return nil, fmt.Errorf("expire session %d: %w", c.sess.SessionID, err)
		}
		if tag.RowsAffected() > 0 {
			expired = append(expired, c.sess)
		}
	}
	return expired, nil
}

func (r *WorkerRepo) RemoveExpiredSessionFromThreads(ctx context.Context, sess ports.WorkerExpiredSession, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var hibernated bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM handoffs
			WHERE session_id = $1 AND state = 'hibernated'
		)
	`, sess.SessionID).Scan(&hibernated); err != nil {
		return nil, fmt.Errorf("check hibernated handoff for expired session %d: %w", sess.SessionID, err)
	}
	if hibernated {
		// Keep open threads, creator role, and mandates intact while the
		// session sleeps in a hibernated handoff awaiting wake-up.
		return nil, nil
	}
	rows, err := q.Query(ctx, `
		DELETE FROM thread_participants
		WHERE session_id = $1
		RETURNING thread_id
	`, sess.SessionID)
	if err != nil {
		return nil, fmt.Errorf("remove expired session %d from threads: %w", sess.SessionID, err)
	}
	var tids []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan removed thread id: %w", err)
		}
		tids = append(tids, tid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Lift any fixed mandate held by this expired session.
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_mode = 'floating',
		    mandate_holder = NULL,
		    mandate_since = NULL,
		    mandate_session = NULL
		WHERE mandate_session = $1
	`, sess.SessionID); err != nil {
		return nil, fmt.Errorf("lift mandate for expired session %d: %w", sess.SessionID, err)
	}

	// Post a system line in each open thread the session left.
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	if sess.Role != "" {
		label = fmt.Sprintf("%s (%s)", label, sess.Role)
	}
	data, _ := json.Marshal(map[string]any{
		"who":    label,
		"reason": "session_expired",
	})
	content := fmt.Sprintf("%s left the thread (session expired after inactivity).", label)
	var openTids []int64
	for _, tid := range tids {
		var state string
		if err := q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, tid).Scan(&state); err != nil {
			continue
		}
		if state != domain.ThreadStateOpen {
			continue
		}
		if _, ok, err := r.InsertSystemMessage(ctx, tid, content, "left", data, &sess.AgentID, &sess.SessionID, now); err != nil {
			return nil, err
		} else if ok {
			openTids = append(openTids, tid)
		}
	}
	return openTids, nil
}

// --- 10. Sweeper: Orphan Actions ---

func (r *WorkerRepo) ListOpenActions(ctx context.Context) ([]ports.WorkerOrphanAction, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.id, a.type, a.state, a.target_session_id, a.target_installation_id,
		       a.origin_thread_id,
		       COALESCE(mi.name, ms.name, ''),
		       a.parameters, a.result, a.requested_at
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines mi ON mi.id = i.machine_id
		LEFT JOIN sessions s ON s.id = a.target_session_id
		LEFT JOIN agents ag ON ag.id = s.agent_id
		LEFT JOIN machines ms ON ms.id = ag.machine_id
		WHERE a.state IN ('requested', 'in_progress')
		  AND a.type <> 'permission_wait'
		ORDER BY a.requested_at ASC, a.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list open actions: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerOrphanAction
	for rows.Next() {
		var a ports.WorkerOrphanAction
		if err := rows.Scan(
			&a.ID, &a.Type, &a.State, &a.TargetSessionID, &a.TargetInstallationID,
			&a.OriginThreadID, &a.MachineName, &a.Parameters, &a.Result, &a.RequestedAt,
		); err != nil {
			return nil, fmt.Errorf("scan open action: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) FailOrphanAction(ctx context.Context, actionID int64, expectedState string, result []byte, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE actions
		SET state = 'failed',
		    result = $1,
		    finished_at = $2
		WHERE id = $3 AND state = $4
	`, result, now, actionID, expectedState)
	if err != nil {
		return false, fmt.Errorf("fail orphan action %d: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) AbandonHandoffByLaunchAction(ctx context.Context, actionID int64, reason string, now time.Time) (int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		handoffID   int64
		sessionID   int64
		triggerKind string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = $1,
		    due_at = NULL,
		    reason = $2
		WHERE action_id = $3 AND state = 'launch'
		RETURNING id, session_id, COALESCE(trigger_kind, 'manual')
	`, now, reason, actionID).Scan(&handoffID, &sessionID, &triggerKind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("abandon handoff by launch action %d: %w", actionID, err)
	}
	if triggerKind == "auto" {
		if err := r.maybeExcludeAfterRepeatedAbandons(ctx, sessionID, now); err != nil {
			return 0, false, err
		}
	}
	return handoffID, true, nil
}

func (r *WorkerRepo) MarkHandoffEndFailedByAction(ctx context.Context, actionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE handoffs
		SET end_mode = 'marked'
		WHERE end_action_id = $1 AND end_mode = 'terminated'
	`, actionID)
	if err != nil {
		return fmt.Errorf("mark handoff end failed for action %d: %w", actionID, err)
	}
	return nil
}

// --- 11. Sweeper: Handoffs Expiration & Gentle End ---

func (r *WorkerRepo) ListActiveHandoffs(ctx context.Context) ([]ports.WorkerActiveHandoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, h.state,
		       h.action_id, COALESCE(a.state, ''), a.result,
		       (s.ended_at IS NOT NULL) AS session_ended,
		       h.due_at
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		LEFT JOIN actions a ON a.id = h.action_id
		WHERE h.state IN ('handoff_note', 'launch')
		ORDER BY h.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list active handoffs: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerActiveHandoff
	for rows.Next() {
		var h ports.WorkerActiveHandoff
		if err := rows.Scan(
			&h.ID, &h.SessionID, &h.AgentID, &h.State,
			&h.ActionID, &h.ActionState, &h.ActionResult,
			&h.SessionEnded, &h.DueAt,
		); err != nil {
			return nil, fmt.Errorf("scan active handoff: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) AbandonHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		sessionID   int64
		triggerKind string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = $1,
		    due_at = NULL,
		    reason = $2
		WHERE id = $3 AND state IN ('handoff_note', 'launch')
		RETURNING session_id, COALESCE(trigger_kind, 'manual')
	`, now, reason, handoffID).Scan(&sessionID, &triggerKind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("abandon handoff %d: %w", handoffID, err)
	}
	if triggerKind == "auto" {
		if err := r.maybeExcludeAfterRepeatedAbandons(ctx, sessionID, now); err != nil {
			return false, err
		}
	}
	return true, nil
}

// SilentlyCancelHandoff transitions a pending handoff_note handoff on an
// already-ended session to abandoned with seen_at set, without running the
// automatic handoff circuit breaker or alerting the operator.
func (r *WorkerRepo) SilentlyCancelHandoff(ctx context.Context, handoffID int64, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET state = 'abandoned',
		    abandoned_at = COALESCE(abandoned_at, $1),
		    seen_at = COALESCE(seen_at, $1),
		    due_at = NULL,
		    reason = COALESCE(NULLIF(reason, ''), $2)
		WHERE id = $3
		  AND state = 'handoff_note'
		  AND successor_session_id IS NULL
	`, now, reason, handoffID)
	if err != nil {
		return false, fmt.Errorf("silently cancel handoff %d: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *WorkerRepo) maybeExcludeAfterRepeatedAbandons(ctx context.Context, sessionID int64, now time.Time) error {
	return suspendAutoHandoffsAfterAbandon(ctx, QuerierFromContext(ctx, r.pool), sessionID, now)
}

// suspendAutoHandoffsAfterAbandon applies the automatic handoff circuit
// breaker once a handoff was abandoned: when the session's abandoned
// automatic relays reach the domain threshold, the session is excluded from
// further automatic handoffs, each of its open threads is told, and a visible
// incident carrying the re-enable action is persisted. The operator can lift
// the exclusion; the next abandonment suspends it again, and only then are
// the thread line and incident repeated.
func suspendAutoHandoffsAfterAbandon(ctx context.Context, q Querier, sessionID int64, now time.Time) error {
	var (
		abandoned   int
		agentID     int64
		ownerUserID int64
		agentName   string
		agentType   string
		adapter     string
		machineName string
		code        string
		role        *string
	)
	err := q.QueryRow(ctx, `
		SELECT (SELECT COUNT(*)::int
		        FROM handoffs ha
		        WHERE ha.session_id = s.id
		          AND ha.state = 'abandoned'
		          AND ha.trigger_kind = 'auto'),
		       s.agent_id, m.owner_user_id, ag.name, COALESCE(ag.agent_type, ''),
		       COALESCE(s.adapter, ''), m.name, COALESCE(s.code, ''), s.role
		FROM sessions s
		JOIN agents ag ON ag.id = s.agent_id
		JOIN machines m ON m.id = ag.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(&abandoned, &agentID, &ownerUserID, &agentName, &agentType, &adapter, &machineName, &code, &role)
	if err != nil {
		return fmt.Errorf("load session %d for the auto handoff breaker: %w", sessionID, err)
	}
	if !domain.AutoHandoffBreakerTripped(abandoned) {
		return nil
	}
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET auto_successor_excluded = TRUE
		WHERE id = $1
		  AND NOT COALESCE(auto_successor_excluded, FALSE)
	`, sessionID)
	if err != nil {
		return fmt.Errorf("exclude session %d after repeated handoff abandons: %w", sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}

	label := fmt.Sprintf("%s@%s#%s", agentName, machineName, code)
	if role != nil && *role != "" {
		label = fmt.Sprintf("%s (%s)", label, *role)
	}
	content := domain.HandoffLineAutoSuspended(label, abandoned)
	data, _ := json.Marshal(map[string]any{
		"session_id":     sessionID,
		"abandoned_auto": abandoned,
	})
	rows, err := q.Query(ctx, `
		SELECT t.id
		FROM threads t
		JOIN thread_participants tp ON tp.thread_id = t.id
		WHERE tp.session_id = $1
		  AND t.state = 'open'
	`, sessionID)
	if err != nil {
		return fmt.Errorf("list open threads of session %d for the auto handoff breaker: %w", sessionID, err)
	}
	// Drain the cursor before writing: one connection cannot pipeline a
	// reader and a writer.
	var threadIDs []int64
	for rows.Next() {
		var threadID int64
		if err := rows.Scan(&threadID); err != nil {
			rows.Close()
			return fmt.Errorf("scan open thread of session %d: %w", sessionID, err)
		}
		threadIDs = append(threadIDs, threadID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, threadID := range threadIDs {
		// The launch_failed event covers the outcome of the failed launches;
		// the event vocabulary is closed by a schema check.
		if _, _, err := insertSystemMessage(ctx, q, threadID, content, "launch_failed", data, &agentID, &sessionID, now); err != nil {
			return err
		}
	}

	var ownerPtr *int64
	if ownerUserID > 0 {
		uid := ownerUserID
		ownerPtr = &uid
	}
	inc := domain.BuildAutoHandoffBreakerIncident(
		sessionID,
		ownerPtr,
		machineName,
		agentName,
		code,
		domain.SessionTool(adapter, agentType),
		label,
		abandoned,
		now,
	)
	if _, err := q.Exec(ctx, `
		INSERT INTO connector_incidents (
			kind, severity, machine, owner_user_id, agent, session_code, tool,
			message, details, occurred_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11)
	`,
		inc.Kind,
		inc.Severity,
		inc.Machine,
		inc.OwnerUserID,
		inc.Agent,
		inc.SessionCode,
		inc.Tool,
		inc.Message,
		string(inc.Details),
		inc.OccurredAt,
		inc.CreatedAt,
	); err != nil {
		return fmt.Errorf("record auto handoff breaker incident for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *WorkerRepo) ListPendingHandoffEnds(ctx context.Context) ([]ports.WorkerPendingHandoffEnd, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, a.machine_id,
		       s.adapter, a.agent_type, COALESCE(s.session_key, ''),
		       s.code, s.pid, COALESCE(s.cwd, ''),
		       h.successor_session_id, (s.ended_at IS NOT NULL) AS session_ended,
		       h.wait_ends_at,
		       EXISTS (
		           SELECT 1
		           FROM actions la
		           LEFT JOIN installations li ON li.id = la.target_installation_id
		           WHERE la.type IN ('agora/host.session.spawn', 'launch')
		             AND NOT (
		                 la.result IS NOT NULL
		                 AND length(btrim(COALESCE(la.result->>'session_id', ''))) > 0
		                 AND btrim(la.result->>'session_id') <> s.id::text
		             )
		             AND (
		                 btrim(COALESCE(la.result->>'session_id', '')) = s.id::text
		                 OR (
		                     length(btrim(COALESCE(s.session_key, ''))) > 0
		                     AND (
		                         btrim(COALESCE(la.result->>'session_key', '')) = btrim(s.session_key)
		                         OR btrim(COALESCE(la.parameters->>'session_key', '')) = btrim(s.session_key)
		                     )
		                     AND (
		                         li.machine_id = a.machine_id
		                         OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = a.machine_id)
		                     )
		                 )
		                 OR (
		                     la.target_session_id = s.id
		                     AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		                 )
		             )
		       ),
		       (SELECT la.origin_thread_id
		        FROM actions la
		        LEFT JOIN installations li ON li.id = la.target_installation_id
		        WHERE la.type IN ('agora/host.session.spawn', 'launch')
		          AND NOT (
		              la.result IS NOT NULL
		              AND length(btrim(COALESCE(la.result->>'session_id', ''))) > 0
		              AND btrim(la.result->>'session_id') <> s.id::text
		          )
		          AND (
		              btrim(COALESCE(la.result->>'session_id', '')) = s.id::text
		              OR (
		                  length(btrim(COALESCE(s.session_key, ''))) > 0
		                  AND (
		                      btrim(COALESCE(la.result->>'session_key', '')) = btrim(s.session_key)
		                      OR btrim(COALESCE(la.parameters->>'session_key', '')) = btrim(s.session_key)
		                  )
		                  AND (
		                      li.machine_id = a.machine_id
		                      OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = a.machine_id)
		                  )
		              )
		              OR (
		                  la.target_session_id = s.id
		                  AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		              )
		          )
		        ORDER BY CASE
		            WHEN btrim(COALESCE(la.result->>'session_id', '')) = s.id::text THEN 0
		            WHEN length(btrim(COALESCE(s.session_key, ''))) > 0 AND (
		                btrim(COALESCE(la.result->>'session_key', '')) = btrim(s.session_key)
		                OR btrim(COALESCE(la.parameters->>'session_key', '')) = btrim(s.session_key)
		            ) THEN 1
		            ELSE 2
		        END, la.id DESC
		        LIMIT 1)
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		JOIN agents a ON a.id = h.agent_id
		WHERE h.state = 'done'
		  AND h.end_mode IS NULL
		  AND h.wait_ends_at IS NOT NULL
		ORDER BY h.wait_ends_at ASC, h.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list pending handoff ends: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingHandoffEnd
	for rows.Next() {
		var p ports.WorkerPendingHandoffEnd
		if err := rows.Scan(
			&p.ID, &p.SessionID, &p.AgentID, &p.MachineID,
			&p.Adapter, &p.AgentType, &p.SessionKey,
			&p.Code, &p.PID, &p.CWD,
			&p.SuccessorSessionID, &p.SessionEnded, &p.WaitEndsAt,
			&p.LaunchedByAgora, &p.OriginThreadID,
		); err != nil {
			return nil, fmt.Errorf("scan pending handoff end: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) CompletePendingHandoffEnd(ctx context.Context, handoffID int64, endMode string, endActionID *int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE handoffs
		SET end_mode = $1,
		    end_action_id = $2,
		    wait_ends_at = NULL
		WHERE id = $3 AND state = 'done' AND end_mode IS NULL AND wait_ends_at IS NOT NULL
	`, endMode, endActionID, handoffID)
	if err != nil {
		return false, fmt.Errorf("complete pending handoff end %d: %w", handoffID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 12. Sweeper: Pending Invitations ---

func (r *WorkerRepo) ListDuePendingInvitations(ctx context.Context, now time.Time) ([]ports.WorkerPendingInvitation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT pi.id, pi.thread_id, pi.agent_id,
		       a.name || '@' || m.name,
		       pi.invited_by_kind, pi.invited_by_label,
		       t.state, pi.created_at, pi.expires_at
		FROM pending_invitations pi
		JOIN agents a ON a.id = pi.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN threads t ON t.id = pi.thread_id
		WHERE pi.state = 'pending' AND pi.expires_at <= $1
		ORDER BY pi.expires_at ASC, pi.id ASC
	`, now)
	if err != nil {
		return nil, fmt.Errorf("list due pending invitations: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerPendingInvitation
	for rows.Next() {
		var inv ports.WorkerPendingInvitation
		if err := rows.Scan(
			&inv.ID, &inv.ThreadID, &inv.AgentID, &inv.AgentHandle,
			&inv.InvitedByKind, &inv.InvitedByLabel,
			&inv.ThreadState, &inv.CreatedAt, &inv.ExpiresAt,
		); err != nil {
			return nil, fmt.Errorf("scan pending invitation: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ExpirePendingInvitation(ctx context.Context, id int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE pending_invitations
		SET state = 'expired', resolved_at = $1
		WHERE id = $2 AND state = 'pending'
	`, now, id)
	if err != nil {
		return false, fmt.Errorf("expire pending invitation %d: %w", id, err)
	}
	return tag.RowsAffected() > 0, nil
}

// --- 13. Sweeper: Availabilities ---

func (r *WorkerRepo) ListExpiredAvailabilities(ctx context.Context, now time.Time) ([]ports.WorkerExpiredAvailability, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT av.id, av.agent_id, a.name, av.team_id, tm.name,
		       av.granted_by, u.display_name, av.expires_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN teams tm ON tm.id = av.team_id
		JOIN users u ON u.id = av.granted_by
		WHERE av.revoked_at IS NULL
		  AND av.expires_at IS NOT NULL
		  AND av.expires_at <= $1
		ORDER BY av.expires_at ASC, av.id ASC
	`, now)
	if err != nil {
		return nil, fmt.Errorf("list expired availabilities: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerExpiredAvailability
	for rows.Next() {
		var av ports.WorkerExpiredAvailability
		if err := rows.Scan(
			&av.ID, &av.AgentID, &av.AgentName, &av.TeamID, &av.TeamName,
			&av.GrantedBy, &av.OwnerName, &av.ExpiresAt,
		); err != nil {
			return nil, fmt.Errorf("scan expired availability: %w", err)
		}
		out = append(out, av)
	}
	return out, rows.Err()
}

func (r *WorkerRepo) ExpireAvailability(ctx context.Context, av ports.WorkerExpiredAvailability, now time.Time) ([]int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE availabilities
		SET revoked_at = $1, revoked_by = $2
		WHERE id = $3 AND revoked_at IS NULL
	`, now, av.GrantedBy, av.ID)
	if err != nil {
		return nil, false, fmt.Errorf("revoke expired availability %d: %w", av.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil, false, nil
	}

	// Release active team announcement takes held by this agent.
	if _, err := q.Exec(ctx, `
		UPDATE announcement_takes at
		SET released_at = $1, released_reason = 'revoked'
		FROM announcements an
		WHERE an.message_id = at.message_id
		  AND an.team_id = $2
		  AND at.agent_id = $3
		  AND at.released_at IS NULL
	`, now, av.TeamID, av.AgentID); err != nil {
		return nil, false, fmt.Errorf("release announcement takes for availability %d: %w", av.ID, err)
	}

	details, _ := json.Marshal(map[string]any{
		"agent_id":   av.AgentID,
		"team_id":    av.TeamID,
		"expires_at": av.ExpiresAt.UTC().Format(time.RFC3339),
	})
	if _, err := q.Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, action, object_type, object_id, details)
		VALUES ($1, 'system', 'availability.expire', 'availability', $2, $3)
	`, now, av.ID, details); err != nil {
		return nil, false, fmt.Errorf("audit expired availability %d: %w", av.ID, err)
	}

	// Remove the agent from all threads of this team and lift any mandate held.
	rows, err := q.Query(ctx, `
		DELETE FROM thread_participants tp
		USING threads t
		WHERE tp.thread_id = t.id
		  AND t.team_id = $1
		  AND tp.agent_id = $2
		RETURNING tp.thread_id
	`, av.TeamID, av.AgentID)
	if err != nil {
		return nil, false, fmt.Errorf("remove expired availability %d from team threads: %w", av.ID, err)
	}
	seen := make(map[int64]struct{})
	var tids []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return nil, false, fmt.Errorf("scan team thread id: %w", err)
		}
		if _, ok := seen[tid]; !ok {
			seen[tid] = struct{}{}
			tids = append(tids, tid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_mode = 'floating',
		    mandate_holder = NULL,
		    mandate_since = NULL,
		    mandate_session = NULL
		WHERE team_id = $1 AND mandate_holder = $2
	`, av.TeamID, av.AgentID); err != nil {
		return nil, false, fmt.Errorf("lift mandate for expired availability %d: %w", av.ID, err)
	}

	evData, _ := json.Marshal(map[string]any{
		"by":      "availability",
		"removed": av.AgentName,
		"team":    av.TeamName,
		"owner":   av.OwnerName,
	})
	content := fmt.Sprintf("%s is no longer available to team %s (availability expired).", av.AgentName, av.TeamName)
	for _, tid := range tids {
		if _, _, err := r.InsertSystemMessage(ctx, tid, content, "removed", evData, nil, nil, now); err != nil {
			return nil, false, err
		}
	}
	return tids, true, nil
}

// --- 14. Sweeper: Retention Purges ---

func (r *WorkerRepo) PurgeOldRecords(
	ctx context.Context,
	activityCutoff, authCutoff time.Time,
	maxRowsPerTable int,
) (ports.WorkerPurgeCounts, error) {
	q := QuerierFromContext(ctx, r.pool)
	var counts ports.WorkerPurgeCounts

	tag, err := q.Exec(ctx, `DELETE FROM activity_minutes WHERE minute < $1`, activityCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge activity_minutes: %w", err)
	}
	counts.ActivityMinutes = tag.RowsAffected()

	tag, err = q.Exec(ctx, `DELETE FROM auth_refusals WHERE last_at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge auth_refusals by age: %w", err)
	}
	counts.AuthRefusals = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM auth_refusals
			WHERE (reason, subject, source_ip) IN (
				SELECT reason, subject, source_ip
				FROM auth_refusals
				ORDER BY last_at DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge auth_refusals by cap: %w", err)
		}
		counts.AuthRefusals += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `
		DELETE FROM ui_logins
		WHERE at < $1
		  AND NOT (new_ip = TRUE AND seen_at IS NULL)
	`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge ui_logins by age: %w", err)
	}
	counts.UILogins = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM ui_logins
			WHERE id IN (
				SELECT id
				FROM ui_logins
				WHERE NOT (new_ip = TRUE AND seen_at IS NULL)
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge ui_logins by cap: %w", err)
		}
		counts.UILogins += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM conduct_events WHERE at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge conduct_events by age: %w", err)
	}
	counts.ConductEvents = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM conduct_events
			WHERE id IN (
				SELECT id
				FROM conduct_events
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge conduct_events by cap: %w", err)
		}
		counts.ConductEvents += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM write_refusals WHERE at < $1`, authCutoff)
	if err != nil {
		return counts, fmt.Errorf("purge write_refusals by age: %w", err)
	}
	counts.WriteRefusals = tag.RowsAffected()

	if maxRowsPerTable > 0 {
		tag, err = q.Exec(ctx, `
			DELETE FROM write_refusals
			WHERE id IN (
				SELECT id
				FROM write_refusals
				ORDER BY at DESC, id DESC
				OFFSET $1
			)
		`, maxRowsPerTable)
		if err != nil {
			return counts, fmt.Errorf("purge write_refusals by cap: %w", err)
		}
		counts.WriteRefusals += tag.RowsAffected()
	}

	tag, err = q.Exec(ctx, `DELETE FROM command_usage WHERE day < $1::date`, authCutoff.UTC())
	if err != nil {
		return counts, fmt.Errorf("purge command_usage by age: %w", err)
	}
	counts.CommandUsage = tag.RowsAffected()

	return counts, nil
}

// ArchiveUnattachedAttachments archives attachments uploaded without a carrier
// message that remain unattached to any message or block after olderThan.
// Rows and underlying objects are never deleted.
func (r *WorkerRepo) ArchiveUnattachedAttachments(ctx context.Context, olderThan, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE attachments att
		SET archived_at = $1, archived_by = 'sweeper'
		WHERE att.message_id IS NULL
		  AND att.archived_at IS NULL
		  AND att.created_at <= $2
		  AND NOT EXISTS (SELECT 1 FROM message_files mf WHERE mf.attachment_id = att.id)
		  AND NOT EXISTS (SELECT 1 FROM blocks b WHERE b.attachment_id = att.id)
		  AND NOT EXISTS (SELECT 1 FROM block_versions bv WHERE bv.attachment_id = att.id)
	`, now, olderThan)
	if err != nil {
		return 0, fmt.Errorf("archive unattached attachments: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ListOpenSessionsForStuckCheck returns all currently open non-human sessions
// for stuck-session detection.
func (r *WorkerRepo) ListOpenSessionsForStuckCheck(ctx context.Context) ([]ports.WorkerActiveSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id,
		       COALESCE(s.code, ''),
		       a.name,
		       a.agent_type,
		       m.name,
		       COALESCE(s.adapter, ''),
		       s.started_at,
		       (SELECT MAX(msg.created_at)
		        FROM messages msg
		        WHERE msg.author_session = s.id AND msg.deleted_at IS NULL)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.retired_at IS NULL
		  AND a.agent_type <> 'human'
		  AND s.ended_at IS NULL
		ORDER BY s.id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list open sessions for stuck check: %w", err)
	}
	defer rows.Close()

	var out []ports.WorkerActiveSession
	for rows.Next() {
		var row ports.WorkerActiveSession
		if err := rows.Scan(
			&row.SessionID,
			&row.Code,
			&row.AgentName,
			&row.AgentType,
			&row.MachineName,
			&row.Adapter,
			&row.StartedAt,
			&row.LastOwnMessageAt,
		); err != nil {
			return nil, fmt.Errorf("scan open session for stuck check: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate open sessions for stuck check: %w", err)
	}
	return out, nil
}

// CancelCompactionsOfEndedSessions cancels open manual compaction actions whose
// target session has ended, returning the cancelled action IDs.
func (r *WorkerRepo) CancelCompactionsOfEndedSessions(ctx context.Context, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		UPDATE actions a
		SET state = 'cancelled',
		    finished_at = $1,
		    result = jsonb_build_object(
		        'observed', 'session_ended',
		        'by', 'sweeper',
		        'session_ended_at', to_char(s.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		    )
		FROM sessions s
		WHERE a.target_session_id = s.id
		  AND s.ended_at IS NOT NULL
		  AND a.type IN ('agora/session.compact', 'compact', 'compacter')
		  AND a.state IN ('requested', 'in_progress')
		RETURNING a.id
	`, now)
	if err != nil {
		return nil, fmt.Errorf("cancel compactions of ended sessions: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan cancelled compaction id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BuildSessionThreadInventory delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error) {
	return (&OrchestrationRepo{pool: r.pool}).BuildSessionThreadInventory(ctx, sessionID, agentID, now)
}

// ListAliveSpawnedSessions delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error) {
	return (&OrchestrationRepo{pool: r.pool}).ListAliveSpawnedSessions(ctx, sessionID)
}

// ListRecentThreadMessages delegates to OrchestrationRepo for emergency
// credit-rescue handoff instruction generation.
func (r *WorkerRepo) ListRecentThreadMessages(ctx context.Context, sessionID int64, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error) {
	return (&OrchestrationRepo{pool: r.pool}).ListRecentThreadMessages(ctx, sessionID, threadIDs, perThread)
}
