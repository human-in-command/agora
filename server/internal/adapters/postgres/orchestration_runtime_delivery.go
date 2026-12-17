package postgres

// Orchestration runtime delivery: claim and release, credit-paused handling,
// session delivery states, heartbeats and compactions.

import (
	"agora/server/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"slices"
	"strings"
	"time"
)

func (r *OrchestrationRepo) ClaimSessionDelivery(ctx context.Context, sessionID, machineID int64, deliverer string, now time.Time) (domain.SessionDeliverer, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.SessionDeliverer
	err := q.QueryRow(ctx, `
		INSERT INTO session_deliverers (session_id, machine_id, deliverer, claimed_at, heartbeat_at)
		VALUES ($1, $2, $3, $4, $4)
		ON CONFLICT (session_id) DO UPDATE
		SET machine_id = EXCLUDED.machine_id,
		    deliverer = EXCLUDED.deliverer,
		    heartbeat_at = EXCLUDED.heartbeat_at
		RETURNING session_id, machine_id, deliverer, claimed_at, heartbeat_at
	`, sessionID, machineID, deliverer, now).Scan(
		&out.SessionID, &out.MachineID, &out.Deliverer, &out.ClaimedAt, &out.HeartbeatAt,
	)
	if err != nil {
		return domain.SessionDeliverer{}, fmt.Errorf("claim delivery for session %d: %w", sessionID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE sessions
		SET deliverer = $2, deliverer_at = $3, last_seen_at = $3
		WHERE id = $1
	`, sessionID, deliverer, now)
	if err != nil {
		return domain.SessionDeliverer{}, fmt.Errorf("sync session deliverer %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ReleaseSessionDelivery(ctx context.Context, sessionID, machineID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		DELETE FROM session_deliverers
		WHERE session_id = $1 AND machine_id = $2
	`, sessionID, machineID)
	if err != nil {
		return fmt.Errorf("release delivery for session %d: %w", sessionID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE sessions
		SET deliverer = NULL, deliverer_at = NULL
		WHERE id = $1
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear session deliverer %d: %w", sessionID, err)
	}
	return nil
}

// deliveryHeldSQL is when the delivery to session s stopped because it is being
// switched to another subscription. Waking it then would put two sessions at
// work in the same files; what it does not get goes to its successor, or to it
// again if the switch is abandoned.
const deliveryHeldSQL = `(
		           SELECT hs.requested_at FROM handoffs hs
		           WHERE hs.session_id = s.id
		             AND hs.state = 'launch'
		             AND hs.parameters->>'credit_switch' = 'true'
		       )`

// switchingSuspensionsSQL lists the providers machine m's owner suspended whose open
// sessions must move elsewhere (domain.SwitchingSuspensions).
const switchingSuspensionsSQL = `ARRAY(
		           SELECT lower(ta.provider)
		           FROM tool_account_choices tac
		           JOIN tool_accounts ta ON ta.id = tac.tool_account_id
		           WHERE ta.owner_user_id = m.owner_user_id
		             AND tac.kind = 'suspended'
		             AND tac.state = 'confirmed'
		           GROUP BY lower(ta.provider)
		           HAVING bool_and(tac.switches_sessions)
		       )`

// deliverySuspended reports whether a session draws on one of these suspended
// providers: what it does not get is delivered to its successor, or to it when the
// provider is resumed.
func deliverySuspended(adapter, agentType string, suspended []string) bool {
	if len(suspended) == 0 {
		return false
	}
	prov := domain.ToolProvider(domain.SessionTool(adapter, agentType))
	return prov != "" && slices.Contains(suspended, prov)
}

type deliverySessionMeta struct {
	state          *domain.DeliverySessionState
	adapter        string
	agentType      string
	model          string
	linkedProvider string
}

// applyCreditPaused sets CreditPaused on each delivery session state whose
// effective provider (session/installation linked account if present, else the
// machine's installation for the tool, else ToolProvider) has a fresh quota
// reading >= 100% blocking the session's model scopes.
func (r *OrchestrationRepo) applyCreditPaused(ctx context.Context, metas []deliverySessionMeta) error {
	if len(metas) == 0 {
		return nil
	}
	now := r.nowUTC()
	ownerSet := make(map[int64]struct{}, len(metas))
	ownerIDs := make([]int64, 0, len(metas))
	for _, m := range metas {
		if m.state.OwnerUserID <= 0 {
			continue
		}
		if _, ok := ownerSet[m.state.OwnerUserID]; !ok {
			ownerSet[m.state.OwnerUserID] = struct{}{}
			ownerIDs = append(ownerIDs, m.state.OwnerUserID)
		}
	}
	if len(ownerIDs) == 0 {
		return nil
	}

	exhaustedByOwnerProv, err := loadExhaustedQuotasByOwner(ctx, r.pool, ownerIDs, now)
	if err != nil {
		return err
	}
	// A paused account holds deliveries as an exhausted one does.
	for _, ownerID := range ownerIDs {
		accounts, err := r.ListToolAccountsByOwner(ctx, ownerID)
		if err != nil {
			return err
		}
		addPausedAccounts(exhaustedByOwnerProv, ownerID, accounts, now)
	}
	if len(exhaustedByOwnerProv) == 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)

	machineSet := make(map[int64]struct{})
	var machineIDs []int64
	for _, m := range metas {
		if m.linkedProvider != "" || len(exhaustedByOwnerProv[m.state.OwnerUserID]) == 0 || m.state.MachineID <= 0 {
			continue
		}
		if _, ok := machineSet[m.state.MachineID]; !ok {
			machineSet[m.state.MachineID] = struct{}{}
			machineIDs = append(machineIDs, m.state.MachineID)
		}
	}
	instProvByMachineTool, err := loadInstallationProvidersByMachine(ctx, q, machineIDs)
	if err != nil {
		return err
	}

	markCreditPausedSessions(metas, exhaustedByOwnerProv, instProvByMachineTool, now)
	return nil
}

// loadExhaustedQuotasByOwner reads the exhausted quota windows per owner and provider.
func loadExhaustedQuotasByOwner(ctx context.Context, pool *pgxpool.Pool, ownerIDs []int64, now time.Time) (map[int64]map[string][]domain.QuotaWindow, error) {
	q := QuerierFromContext(ctx, pool)
	qRows, err := q.Query(ctx, `
		SELECT ta.owner_user_id, lower(ta.provider), q.scope, q.window_name,
		       q.utilization, q.resets_at, q.measured_at
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = ANY($1::bigint[])
		  AND q.utilization IS NOT NULL
		  AND q.utilization >= $2
		  AND q.measured_at >= $3
		  AND (q.resets_at IS NULL OR q.resets_at > $4)
	`, ownerIDs, domain.WallThreshold, now.Add(-domain.CreditMeasureMaxAge), now)
	if err != nil {
		return nil, fmt.Errorf("load exhausted quotas for delivery state: %w", err)
	}
	defer qRows.Close()

	exhaustedByOwnerProv := make(map[int64]map[string][]domain.QuotaWindow)
	for qRows.Next() {
		var (
			ownerID int64
			prov    string
			w       domain.QuotaWindow
		)
		if err := qRows.Scan(&ownerID, &prov, &w.Scope, &w.WindowName, &w.Utilization, &w.ResetsAt, &w.MeasuredAt); err != nil {
			return nil, fmt.Errorf("scan exhausted quota for delivery state: %w", err)
		}
		if exhaustedByOwnerProv[ownerID] == nil {
			exhaustedByOwnerProv[ownerID] = make(map[string][]domain.QuotaWindow)
		}
		exhaustedByOwnerProv[ownerID][prov] = append(exhaustedByOwnerProv[ownerID][prov], w)
	}
	if err := qRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate exhausted quotas for delivery state: %w", err)
	}
	return exhaustedByOwnerProv, nil
}

// loadInstallationProvidersByMachine reads each machine's installation providers by
// normalized tool name.
func loadInstallationProvidersByMachine(ctx context.Context, q Querier, machineIDs []int64) (map[int64]map[string]string, error) {
	instProvByMachineTool := make(map[int64]map[string]string)
	if len(machineIDs) == 0 {
		return instProvByMachineTool, nil
	}
	iRows, err := q.Query(ctx, `
		SELECT i.machine_id, lower(i.tool), lower(ta.provider)
		FROM installations i
		JOIN tool_accounts ta ON ta.id = i.tool_account_id
		WHERE i.machine_id = ANY($1::bigint[])
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("load machine installation providers for delivery state: %w", err)
	}
	defer iRows.Close()
	for iRows.Next() {
		var (
			machID int64
			tool   string
			prov   string
		)
		if err := iRows.Scan(&machID, &tool, &prov); err != nil {
			return nil, fmt.Errorf("scan machine installation provider: %w", err)
		}
		normTool := strings.ToLower(domain.NormalizeToolAlias(tool))
		if instProvByMachineTool[machID] == nil {
			instProvByMachineTool[machID] = make(map[string]string)
		}
		instProvByMachineTool[machID][normTool] = prov
	}
	if err := iRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machine installation providers: %w", err)
	}
	return instProvByMachineTool, nil
}

// markCreditPausedSessions flags the sessions whose tool provider hits an exhausted quota.
func markCreditPausedSessions(metas []deliverySessionMeta, exhaustedByOwnerProv map[int64]map[string][]domain.QuotaWindow, instProvByMachineTool map[int64]map[string]string, now time.Time) {
	for _, m := range metas {
		byProv := exhaustedByOwnerProv[m.state.OwnerUserID]
		if len(byProv) == 0 {
			continue
		}
		tool := domain.SessionTool(m.adapter, m.agentType)
		prov := strings.ToLower(strings.TrimSpace(m.linkedProvider))
		if prov == "" && tool != "" {
			normTool := strings.ToLower(domain.NormalizeToolAlias(tool))
			prov = instProvByMachineTool[m.state.MachineID][normTool]
		}
		if prov == "" && tool != "" {
			prov = domain.ToolProvider(tool)
		}
		if prov == "" {
			continue
		}
		if exhausted := domain.CreditExhausted(byProv[prov], domain.ScopesForModel(tool, m.model, prov), now); exhausted != nil {
			m.state.CreditPaused = true
			if exhausted.ResetsAt != nil {
				resetAt := exhausted.ResetsAt.UTC()
				m.state.CreditPausedUntil = &resetAt
			}
		}
	}
}

func (r *OrchestrationRepo) GetDeliverySessionState(ctx context.Context, sessionID int64) (domain.DeliverySessionState, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		st             domain.DeliverySessionState
		deliverer      *string
		blocked        *string
		adapter        string
		agentType      string
		model          string
		linkedProvider string
		suspended      []string
	)
	err := q.QueryRow(ctx, `
		SELECT s.id, s.agent_id, a.machine_id, m.owner_user_id, s.code, s.wake_mode,
		       COALESCE(sd.deliverer, s.deliverer),
		       `+deliveryHeldSQL+`, s.ended_at, s.inbox_msg_cursor, s.inbox_bc_cursor,
		       s.delivery_blocked, s.adapter, a.agent_type,
		       COALESCE(s.model, ''), COALESCE(ta_sess.provider, ''),
		       `+switchingSuspensionsSQL+`
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN installations inst_sess ON inst_sess.id = s.installation_id
		LEFT JOIN tool_accounts ta_sess ON ta_sess.id = COALESCE(s.tool_account_id, inst_sess.tool_account_id)
		WHERE s.id = $1
	`, sessionID).Scan(
		&st.SessionID, &st.AgentID, &st.MachineID, &st.OwnerUserID, &st.Code, &st.WakeMode,
		&deliverer, &st.HeldAt, &st.EndedAt, &st.InboxMsgCursor, &st.InboxBCCursor,
		&blocked, &adapter, &agentType, &model, &linkedProvider, &suspended,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeliverySessionState{}, domain.ErrNotFound
		}
		return domain.DeliverySessionState{}, fmt.Errorf("get delivery state for session %d: %w", sessionID, err)
	}
	if deliverer != nil {
		st.Deliverer = *deliverer
	}
	if blocked != nil {
		st.DeliveryBlocked = *blocked
	}
	st.Suspended = deliverySuspended(adapter, agentType, suspended)
	if err := r.applyCreditPaused(ctx, []deliverySessionMeta{{
		state:          &st,
		adapter:        adapter,
		agentType:      agentType,
		model:          model,
		linkedProvider: linkedProvider,
	}}); err != nil {
		return domain.DeliverySessionState{}, err
	}
	return st, nil
}

func (r *OrchestrationRepo) GetDeliverySessionStates(ctx context.Context, sessionIDs []int64) (map[int64]domain.DeliverySessionState, error) {
	out := make(map[int64]domain.DeliverySessionState, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, a.machine_id, m.owner_user_id, s.code, s.wake_mode,
		       COALESCE(sd.deliverer, s.deliverer),
		       `+deliveryHeldSQL+`, s.ended_at, s.inbox_msg_cursor, s.inbox_bc_cursor,
		       s.delivery_blocked, s.adapter, a.agent_type,
		       COALESCE(s.model, ''), COALESCE(ta_sess.provider, ''),
		       `+switchingSuspensionsSQL+`
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN installations inst_sess ON inst_sess.id = s.installation_id
		LEFT JOIN tool_accounts ta_sess ON ta_sess.id = COALESCE(s.tool_account_id, inst_sess.tool_account_id)
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("get delivery states for %d sessions: %w", len(sessionIDs), err)
	}
	defer rows.Close()

	states := make([]domain.DeliverySessionState, 0, len(sessionIDs))
	metas := make([]deliverySessionMeta, 0, len(sessionIDs))
	for rows.Next() {
		var (
			st             domain.DeliverySessionState
			deliverer      *string
			blocked        *string
			adapter        string
			agentType      string
			model          string
			linkedProvider string
			suspended      []string
		)
		if err := rows.Scan(
			&st.SessionID, &st.AgentID, &st.MachineID, &st.OwnerUserID, &st.Code, &st.WakeMode,
			&deliverer, &st.HeldAt, &st.EndedAt, &st.InboxMsgCursor, &st.InboxBCCursor,
			&blocked, &adapter, &agentType, &model, &linkedProvider, &suspended,
		); err != nil {
			return nil, fmt.Errorf("scan delivery session state: %w", err)
		}
		if deliverer != nil {
			st.Deliverer = *deliverer
		}
		if blocked != nil {
			st.DeliveryBlocked = *blocked
		}
		st.Suspended = deliverySuspended(adapter, agentType, suspended)
		states = append(states, st)
		metas = append(metas, deliverySessionMeta{
			adapter:        adapter,
			agentType:      agentType,
			model:          model,
			linkedProvider: linkedProvider,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate delivery session states: %w", err)
	}
	for i := range states {
		metas[i].state = &states[i]
	}
	if err := r.applyCreditPaused(ctx, metas); err != nil {
		return nil, err
	}
	for _, st := range states {
		out[st.SessionID] = st
	}
	return out, nil
}

// UpdateDeliveryHeartbeat: the heartbeat writes delivery_blocked only with
// author 'delivery', and clears only its own state — an empty blocked never
// erases a 'turn' failure, a non-empty one never overwrites it.
func (r *OrchestrationRepo) UpdateDeliveryHeartbeat(ctx context.Context, sessionID int64, blocked *string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if blocked == nil {
		_, err := q.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, now)
		if err != nil {
			return fmt.Errorf("update delivery heartbeat for session %d: %w", sessionID, err)
		}
	} else {
		// last_seen_at is always refreshed; only the three blocked columns
		// depend on the author.
		if _, err := q.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, now); err != nil {
			return fmt.Errorf("update delivery heartbeat for session %d: %w", sessionID, err)
		}
		trimmed := strings.TrimSpace(*blocked)
		var query string
		var args []any
		if trimmed != "" {
			trimmed = domain.TruncateRunes(trimmed, 200)
			// Never overwrite a turn-authored state.
			query = `UPDATE sessions
			         SET delivery_blocked = $3,
			             delivery_blocked_at = $4,
			             delivery_blocked_author = 'delivery'
			         WHERE id = $1
			           AND (delivery_blocked_author IS NULL OR delivery_blocked_author <> 'turn')`
			args = []any{sessionID, now, trimmed, now}
		} else {
			// An empty heartbeat clears only a delivery-authored (or legacy
			// NULL) state.
			query = `UPDATE sessions
			         SET delivery_blocked = NULL,
			             delivery_blocked_at = NULL,
			             delivery_blocked_author = NULL
			         WHERE id = $1
			           AND (delivery_blocked_author IS NULL OR delivery_blocked_author = 'delivery')`
			args = []any{sessionID, now}
		}
		if _, err := q.Exec(ctx, query, args...); err != nil {
			return fmt.Errorf("update delivery blockage for session %d: %w", sessionID, err)
		}
	}
	_, _ = q.Exec(ctx, `UPDATE session_deliverers SET heartbeat_at = $2 WHERE session_id = $1`, sessionID, now)
	return nil
}

// SetTurnFailureBlockage: a failed turn sets the state with author 'turn'.
func (r *OrchestrationRepo) SetTurnFailureBlockage(ctx context.Context, sessionID int64, cause string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := domain.TruncateRunes(strings.TrimSpace(cause), 200)
	if trimmed == "" {
		return nil
	}
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET delivery_blocked = $2,
		    delivery_blocked_at = $3,
		    delivery_blocked_author = 'turn'
		WHERE id = $1 AND ended_at IS NULL
	`, sessionID, trimmed, now)
	if err != nil {
		return fmt.Errorf("set turn failure blockage for session %d: %w", sessionID, err)
	}
	return nil
}

// ClearTurnBlockage: a successful turn clears only a 'turn' state; clearing
// nothing (no state, or a 'delivery' state) is a no-op.
func (r *OrchestrationRepo) ClearTurnBlockage(ctx context.Context, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET delivery_blocked = NULL,
		    delivery_blocked_at = NULL,
		    delivery_blocked_author = NULL
		WHERE id = $1 AND delivery_blocked_author = 'turn'
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear turn blockage for session %d: %w", sessionID, err)
	}
	return nil
}

// HasOtherDeliveryClaimSince implements ports.ConnectorDeliveryParityRepository.
// deliverer_at moves at every claim, including one that renews an older claim.
func (r *OrchestrationRepo) HasOtherDeliveryClaimSince(ctx context.Context, machineID int64, since time.Time, known []int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var found bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM session_deliverers sd
			JOIN sessions s ON s.id = sd.session_id
			WHERE sd.machine_id = $1 AND sd.deliverer = 'connector'
			  AND s.ended_at IS NULL AND s.deliverer_at > $2
			  AND NOT (s.id = ANY($3::bigint[]))
		)
	`, machineID, since, known).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("check delivery claims of machine %d: %w", machineID, err)
	}
	return found, nil
}

// UpdateDeliveryBlockageOnly updates delivery_blocked/delivery_blocked_at without
// refreshing last_seen_at or session_deliverers.heartbeat_at (used when listening=false).
// UpdateDeliveryBlockageOnly updates delivery_blocked/delivery_blocked_at without
// refreshing last_seen_at or session_deliverers.heartbeat_at (used when
// listening=false). Same author rule as the heartbeat: it writes only with
// author 'delivery' and never overwrites or clears a 'turn' state.
func (r *OrchestrationRepo) UpdateDeliveryBlockageOnly(ctx context.Context, sessionID int64, blocked string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := strings.TrimSpace(blocked)
	var query string
	var args []any
	if trimmed != "" {
		trimmed = domain.TruncateRunes(trimmed, 200)
		query = `UPDATE sessions
		         SET delivery_blocked = $2,
		             delivery_blocked_at = $3,
		             delivery_blocked_author = 'delivery'
		         WHERE id = $1
		           AND (delivery_blocked_author IS NULL OR delivery_blocked_author <> 'turn')`
		args = []any{sessionID, trimmed, now}
	} else {
		query = `UPDATE sessions
		         SET delivery_blocked = NULL,
		             delivery_blocked_at = NULL,
		             delivery_blocked_author = NULL
		         WHERE id = $1
		           AND (delivery_blocked_author IS NULL OR delivery_blocked_author = 'delivery')`
		args = []any{sessionID}
	}
	if _, err := q.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("update delivery blockage only for session %d: %w", sessionID, err)
	}
	return nil
}

// GetMaxDeliveryIDs returns the current highest message ID and breadcrumb ID.
func (r *OrchestrationRepo) GetMaxDeliveryIDs(ctx context.Context) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var maxMsg, maxBC int64
	if err := q.QueryRow(ctx, `
		SELECT COALESCE((SELECT MAX(id) FROM messages), 0),
		       COALESCE((SELECT MAX(id) FROM breadcrumbs), 0)
	`).Scan(&maxMsg, &maxBC); err != nil {
		return 0, 0, fmt.Errorf("query max delivery ids: %w", err)
	}
	return maxMsg, maxBC, nil
}

// GetSessionSuccessorID returns the most recent successor session ID for an ended session, if any.
func (r *OrchestrationRepo) GetSessionSuccessorID(ctx context.Context, sessionID int64) (*int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var succID int64
	err := q.QueryRow(ctx, `
		SELECT id
		FROM sessions
		WHERE relaunch_of = $1
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&succID)
	if err == nil {
		return &succID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("query session successor by relaunch_of for %d: %w", sessionID, err)
	}
	err = q.QueryRow(ctx, `
		SELECT successor_session_id
		FROM handoffs
		WHERE source_session_id = $1
		  AND successor_session_id IS NOT NULL
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&succID)
	if err == nil {
		return &succID, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return nil, fmt.Errorf("query session successor by handoff for %d: %w", sessionID, err)
}

// GetSessionContextUsed returns the previously recorded context_used for a session, if any.
func (r *OrchestrationRepo) GetSessionContextUsed(ctx context.Context, sessionID int64) (*int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ctxUsed *int
	err := q.QueryRow(ctx, `
		SELECT context_used
		FROM session_metrics
		WHERE session_id = $1
	`, sessionID).Scan(&ctxUsed)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query session context_used for %d: %w", sessionID, err)
	}
	return ctxUsed, nil
}

// CompleteOpenCompactionsForSession closes all open manual compaction actions
// for a session as 'done' when a metrics update observes context dropping by >50%.
func (r *OrchestrationRepo) CompleteOpenCompactionsForSession(
	ctx context.Context,
	sessionID int64,
	contextBefore, contextAfter int,
	now time.Time,
) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	resJSON, _ := json.Marshal(map[string]any{
		"observed":       "metrics",
		"context_before": contextBefore,
		"context_after":  contextAfter,
	})
	rows, err := q.Query(ctx, `
		UPDATE actions
		SET state = 'done',
		    finished_at = $2,
		    result = $3::jsonb
		WHERE target_session_id = $1
		  AND type IN ('agora/session.compact', 'compact', 'compacter')
		  AND state IN ('requested', 'in_progress')
		RETURNING id
	`, sessionID, now, resJSON)
	if err != nil {
		return nil, fmt.Errorf("complete open compactions for session %d: %w", sessionID, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan completed compaction id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
