package postgres

// OrchestrationRepo core: struct, constructor, clock, interface checks, tool accounts
// and quota access.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"time"
)

// OrchestrationRepo implements ports.OrchestrationRepository backed by PostgreSQL.
type OrchestrationRepo struct {
	pool  *pgxpool.Pool
	clock ports.Clock
}

var _ ports.OrchestrationRepository = (*OrchestrationRepo)(nil)
var _ ports.OrchestrationAuthzRepository = (*OrchestrationRepo)(nil)
var _ ports.OrchestrationLevelRepository = (*OrchestrationRepo)(nil)

// NewOrchestrationRepo creates an OrchestrationRepo bound to pool.
func NewOrchestrationRepo(pool *pgxpool.Pool) *OrchestrationRepo {
	return &OrchestrationRepo{pool: pool}
}

// WithClock binds an explicit clock for time-dependent delivery checks (such as
// CreditPaused freshness and reset boundaries) in deterministic tests.
func (r *OrchestrationRepo) WithClock(c ports.Clock) *OrchestrationRepo {
	r.clock = c
	return r
}

func (r *OrchestrationRepo) nowUTC() time.Time {
	if r != nil && r.clock != nil {
		return r.clock.Now().UTC()
	}
	return time.Now().UTC()
}

func nullableText(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func nullableJSON(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

func (r *OrchestrationRepo) UpsertToolAccount(ctx context.Context, acc domain.ToolAccount) (domain.ToolAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	// One rule, applied where every account input goes through: a local
	// account's provider is "local", never the endpoint's id.
	acc = domain.NormalizeToolAccount(acc)
	// A key that carries an alias reaches the account it was merged into.
	if target, ok, err := r.aliasedToolAccount(ctx, acc.OwnerUserID, acc.Key); err != nil {
		return domain.ToolAccount{}, err
	} else if ok {
		return target, nil
	}
	accType := strings.ToLower(strings.TrimSpace(acc.Type))
	if !domain.IsValidAccountType(accType) {
		accType = domain.AccountTypeSubscription
	}
	tier := domain.NormalizeBillingTier(acc.BillingTier, accType)
	var (
		out                 domain.ToolAccount
		billingTier         string
		billingTierOverride *string
		preferredTool       *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, billing_tier, preferred_tool, capabilities, key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (owner_user_id, key) DO UPDATE
		SET provider = EXCLUDED.provider,
		    label = EXCLUDED.label,
		    type = EXCLUDED.type,
		    billing_tier = CASE WHEN $9 THEN EXCLUDED.billing_tier ELSE tool_accounts.billing_tier END,
		    preferred_tool = COALESCE(EXCLUDED.preferred_tool, tool_accounts.preferred_tool),
		    -- a writer holding an older read has no "trial" key: it keeps the trial
		    -- another launch took meanwhile; only an explicit null ends it
		    capabilities = CASE
		        WHEN EXCLUDED.capabilities IS NULL THEN tool_accounts.capabilities
		        WHEN jsonb_typeof(tool_accounts.capabilities->'trial') = 'object'
		             AND NOT (EXCLUDED.capabilities ? 'trial')
		            THEN EXCLUDED.capabilities || jsonb_build_object('trial', tool_accounts.capabilities->'trial')
		        ELSE EXCLUDED.capabilities
		    END
		RETURNING id, owner_user_id, provider, label, type, billing_tier, billing_tier_override, billing_tier_override_at, preferred_tool, capabilities, key, created_at
	`, acc.OwnerUserID, acc.Provider, acc.Label, accType, string(tier), nullableText(acc.PreferredTool),
		nullableJSON(acc.Capabilities), acc.Key, strings.TrimSpace(string(acc.BillingTier)) != "").Scan(
		&out.ID, &out.OwnerUserID, &out.Provider, &out.Label, &out.Type,
		&billingTier, &billingTierOverride, &out.BillingTierOverrideAt, &preferredTool, &out.Capabilities, &out.Key, &out.CreatedAt,
	)
	if err != nil {
		return domain.ToolAccount{}, fmt.Errorf("upsert tool account %q: %w", acc.Key, err)
	}
	out.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), out.Type)
	if billingTierOverride != nil {
		out.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(*billingTierOverride)))
	}
	if preferredTool != nil {
		out.PreferredTool = *preferredTool
	}
	out.ManualOnly = acc.ManualOnly
	out.Suspended = acc.Suspended
	out.AutoPick = acc.AutoPick
	return out, nil
}

func (r *OrchestrationRepo) ListToolAccountsByOwner(ctx context.Context, ownerUserID int64) ([]domain.ToolAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT ta.id, ta.owner_user_id, ta.provider, ta.label, ta.type,
		       ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''),
		       ta.capabilities, ta.key, ta.created_at,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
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
		return nil, fmt.Errorf("list tool accounts for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.ToolAccount, 0)
	for rows.Next() {
		var (
			ta                  domain.ToolAccount
			billingTier         string
			billingTierOverride string
			autoPickState       string
		)
		if err := rows.Scan(
			&ta.ID, &ta.OwnerUserID, &ta.Provider, &ta.Label, &ta.Type,
			&billingTier, &billingTierOverride, &ta.BillingTierOverrideAt, &ta.PreferredTool,
			&ta.Capabilities, &ta.Key, &ta.CreatedAt, &ta.ManualOnly, &ta.Suspended, &ta.ZDR, &ta.Supervised, &autoPickState, &ta.Weight,
		); err != nil {
			return nil, fmt.Errorf("scan tool account: %w", err)
		}
		ta.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), ta.Type)
		ta.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(billingTierOverride)))
		ta.AutoPick = domain.EffectiveAutoPick(autoPickState, domain.EffectiveAccountBillingTier(ta))
		out = append(out, ta)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tool accounts: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetToolAccountByOwnerAndProvider(ctx context.Context, ownerUserID int64, provider string) (domain.ToolAccount, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		ta                  domain.ToolAccount
		billingTier         string
		billingTierOverride string
		autoPickState       string
	)
	err := q.QueryRow(ctx, `
		SELECT ta.id, ta.owner_user_id, ta.provider, ta.label, ta.type,
		       ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''),
		       ta.capabilities, ta.key, ta.created_at,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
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
		WHERE ta.owner_user_id = $1 AND lower(ta.provider) = lower($2)
		ORDER BY
			CASE WHEN EXISTS (
				SELECT 1
				FROM installations i
				JOIN machines m ON m.id = i.machine_id
				WHERE m.retired_at IS NULL
				  AND (
					  i.tool_account_id = ta.id
					  OR EXISTS (
						  SELECT 1
						  FROM installation_accounts ia
						  WHERE ia.installation_id = i.id
						    AND ia.tool_account_id = ta.id
					  )
				  )
			) THEN 0 ELSE 1 END ASC,
			ta.id ASC
		LIMIT 1
	`, ownerUserID, provider).Scan(
		&ta.ID, &ta.OwnerUserID, &ta.Provider, &ta.Label, &ta.Type,
		&billingTier, &billingTierOverride, &ta.BillingTierOverrideAt, &ta.PreferredTool,
		&ta.Capabilities, &ta.Key, &ta.CreatedAt, &ta.ManualOnly, &ta.Suspended, &ta.ZDR, &ta.Supervised, &autoPickState, &ta.Weight,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ToolAccount{}, domain.ErrNotFound
		}
		return domain.ToolAccount{}, fmt.Errorf("get tool account for owner %d provider %q: %w", ownerUserID, provider, err)
	}
	ta.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), ta.Type)
	ta.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(billingTierOverride)))
	ta.AutoPick = domain.EffectiveAutoPick(autoPickState, domain.EffectiveAccountBillingTier(ta))
	return ta, nil
}

func (r *OrchestrationRepo) UpsertQuota(ctx context.Context, ownerUserID int64, qw domain.QuotaWindow) (domain.QuotaWindow, error) {
	q := QuerierFromContext(ctx, r.pool)
	qw.WindowName = domain.NormalizeQuotaWindow(qw.WindowName)
	reliability := strings.TrimSpace(qw.Reliability)
	if reliability == "" {
		reliability = "observed"
	}
	source := strings.TrimSpace(qw.Source)
	if source == "" {
		source = "connector"
	}
	var (
		out     domain.QuotaWindow
		machine *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO quotas (
			tool_account_id, scope, window_name, utilization, resets_at,
			measured_at, source, reliability, machine
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (tool_account_id, scope, window_name) DO UPDATE
		SET utilization = EXCLUDED.utilization,
		    resets_at = EXCLUDED.resets_at,
		    measured_at = EXCLUDED.measured_at,
		    source = EXCLUDED.source,
		    reliability = EXCLUDED.reliability,
		    machine = EXCLUDED.machine
		RETURNING id, tool_account_id, scope, window_name, utilization,
		          resets_at, measured_at, source, reliability, machine
	`, qw.ToolAccountID, qw.Scope, qw.WindowName, qw.Utilization, qw.ResetsAt,
		qw.MeasuredAt, source, reliability, nullableText(qw.Machine)).Scan(
		&out.ID, &out.ToolAccountID, &out.Scope, &out.WindowName, &out.Utilization,
		&out.ResetsAt, &out.MeasuredAt, &out.Source, &out.Reliability, &machine,
	)
	if err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("upsert quota window %s/%s: %w", qw.Scope, qw.WindowName, err)
	}
	if legacy := domain.LegacyQuotaWindowAlias(out.WindowName); legacy != "" {
		_, _ = q.Exec(ctx, `
			DELETE FROM quotas
			WHERE tool_account_id = $1 AND scope = $2 AND window_name = $3
		`, out.ToolAccountID, out.Scope, legacy)
	}
	if machine != nil {
		out.Machine = *machine
	}

	if _, err := q.Exec(ctx, `
		INSERT INTO quota_history (
			owner_user_id, tool_account_id, scope, window_name,
			utilization, resets_at, measured_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, ownerUserID, out.ToolAccountID, out.Scope, out.WindowName,
		out.Utilization, out.ResetsAt, out.MeasuredAt); err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("append quota history: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ListQuotasByOwner(ctx context.Context, ownerUserID int64) ([]domain.QuotaWindow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT q.id, q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1
		ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list quotas for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.QuotaWindow, 0)
	for rows.Next() {
		var (
			qw      domain.QuotaWindow
			machine *string
		)
		if err := rows.Scan(
			&qw.ID, &qw.ToolAccountID, &qw.Scope, &qw.WindowName, &qw.Utilization,
			&qw.ResetsAt, &qw.MeasuredAt, &qw.Source, &qw.Reliability, &machine,
		); err != nil {
			return nil, fmt.Errorf("scan quota window: %w", err)
		}
		if machine != nil {
			qw.Machine = *machine
		}
		out = append(out, qw)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quota windows: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ListOpenSessionsForArbitration(ctx context.Context, ownerUserID int64) ([]domain.ArbitrationSession, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, COALESCE(s.adapter, ''), COALESCE(a.agent_type, ''),
		       COALESCE(s.model, ''), s.started_at,
		       (SELECT MAX(msg.created_at)
		        FROM messages msg
		        WHERE msg.author_session = s.id
		          AND msg.deleted_at IS NULL
		          AND msg.kind <> 'system'),
		       m.id,
		       s.tool_account_id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND s.ended_at IS NULL
		ORDER BY s.id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list open sessions for arbitration for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.ArbitrationSession, 0)
	for rows.Next() {
		var s domain.ArbitrationSession
		if err := rows.Scan(
			&s.SessionID, &s.Adapter, &s.AgentType,
			&s.Model, &s.StartedAt, &s.LastOwnMessageAt, &s.MachineID, &s.ToolAccountID,
		); err != nil {
			return nil, fmt.Errorf("scan arbitration session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate arbitration sessions: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetUserAutoSwitchOnUnavailable(ctx context.Context, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var enabled bool
	err := q.QueryRow(ctx, `
		SELECT auto_switch_on_unavailable
		FROM users
		WHERE id = $1
	`, userID).Scan(&enabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DefaultAutoSwitchOnUnavailable, nil
		}
		return false, fmt.Errorf("get auto_switch_on_unavailable for user %d: %w", userID, err)
	}
	return enabled, nil
}
