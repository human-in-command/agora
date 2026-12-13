package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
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
		    capabilities = COALESCE(EXCLUDED.capabilities, tool_accounts.capabilities)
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

func (r *OrchestrationRepo) UpsertInstallation(ctx context.Context, inst domain.Installation) (domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	compat := strings.TrimSpace(inst.CompatStatus)
	if compat == "" {
		compat = domain.CompatStatusUnknown
	}
	var (
		out       domain.Installation
		ver       *string
		testedMin *string
		testedMax *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO installations (
			machine_id, tool, version, tool_account_id, capabilities,
			measured_at, tested_min_version, tested_max_version, compat_status
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (machine_id, tool) DO UPDATE
		SET version = EXCLUDED.version,
		    tool_account_id = COALESCE(EXCLUDED.tool_account_id, installations.tool_account_id),
		    capabilities = COALESCE(EXCLUDED.capabilities, installations.capabilities),
		    measured_at = EXCLUDED.measured_at,
		    tested_min_version = EXCLUDED.tested_min_version,
		    tested_max_version = EXCLUDED.tested_max_version,
		    compat_status = EXCLUDED.compat_status
		RETURNING id, machine_id, tool, version, tool_account_id, capabilities,
		          measured_at, tested_min_version, tested_max_version, compat_status
	`, inst.MachineID, inst.Tool, nullableText(inst.Version), inst.ToolAccountID,
		nullableJSON(inst.Capabilities), inst.MeasuredAt,
		nullableText(inst.TestedMinVersion), nullableText(inst.TestedMaxVersion), compat).Scan(
		&out.ID, &out.MachineID, &out.Tool, &ver, &out.ToolAccountID,
		&out.Capabilities, &out.MeasuredAt, &testedMin, &testedMax, &out.CompatStatus,
	)
	if err != nil {
		return domain.Installation{}, fmt.Errorf("upsert installation %q on machine %d: %w", inst.Tool, inst.MachineID, err)
	}
	if ver != nil {
		out.Version = *ver
	}
	if testedMin != nil {
		out.TestedMinVersion = *testedMin
	}
	if testedMax != nil {
		out.TestedMaxVersion = *testedMax
	}
	out.MachineName = inst.MachineName
	return out, nil
}

func (r *OrchestrationRepo) ListInstallationsByMachine(ctx context.Context, machineID int64) ([]domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = (SELECT owner_user_id FROM machines WHERE id = $1)
		  AND (m.retired_at IS NULL OR m.id = $1)
		ORDER BY i.tool ASC, i.id ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list installations for machine %d: %w", machineID, err)
	}
	defer rows.Close()
	all, err := scanInstallations(rows)
	if err != nil {
		return nil, err
	}
	// The owner's other machines are read for the models of the subscriptions they share.
	out := make([]domain.Installation, 0, len(all))
	for _, inst := range domain.ShareSubscriptionModels(all) {
		if inst.MachineID == machineID {
			out = append(out, inst)
		}
	}
	if err := r.hydrateInstallationAccounts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *OrchestrationRepo) ListInstallationsByOwner(ctx context.Context, ownerUserID int64) ([]domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC, i.tool ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list installations for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()
	all, err := scanInstallations(rows)
	if err != nil {
		return nil, err
	}
	shared := domain.ShareSubscriptionModels(all)
	if err := r.hydrateInstallationAccounts(ctx, shared); err != nil {
		return nil, err
	}
	return shared, nil
}

func (r *OrchestrationRepo) hydrateInstallationAccounts(ctx context.Context, insts []domain.Installation) error {
	if len(insts) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(insts))
	for _, inst := range insts {
		ids = append(ids, inst.ID)
	}
	byInst, err := r.ListInstallationAccountsByInstallationIDs(ctx, ids)
	if err != nil {
		return err
	}
	for i := range insts {
		if accs := byInst[insts[i].ID]; len(accs) > 0 {
			insts[i].Accounts = accs
		}
	}
	return nil
}

func (r *OrchestrationRepo) UpsertInstallationAccount(ctx context.Context, ia domain.InstallationAccount) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO installation_accounts (
			installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (installation_id, tool_account_id) DO UPDATE
		SET models = COALESCE(EXCLUDED.models, installation_accounts.models),
		    max_slots = COALESCE(EXCLUDED.max_slots, installation_accounts.max_slots),
		    available_slots = COALESCE(EXCLUDED.available_slots, installation_accounts.available_slots),
		    available = COALESCE(EXCLUDED.available, installation_accounts.available),
		    status = COALESCE(EXCLUDED.status, installation_accounts.status),
		    warm = COALESCE(EXCLUDED.warm, installation_accounts.warm),
		    measured_at = COALESCE(EXCLUDED.measured_at, installation_accounts.measured_at)
	`, ia.InstallationID, ia.ToolAccountID, nullableJSON(ia.Models), ia.MaxSlots, ia.AvailableSlots, ia.Available, nullableText(ia.Status), ia.Warm, ia.MeasuredAt)
	if err != nil {
		return fmt.Errorf("upsert installation account (%d, %d): %w", ia.InstallationID, ia.ToolAccountID, err)
	}
	return nil
}

func (r *OrchestrationRepo) SyncInstallationAccounts(ctx context.Context, installationID int64, accounts []domain.InstallationAccount) error {
	q := QuerierFromContext(ctx, r.pool)
	keepIDs := make([]int64, 0, len(accounts))
	for _, ia := range accounts {
		ia.InstallationID = installationID
		if _, err := q.Exec(ctx, `
			INSERT INTO installation_accounts (
				installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (installation_id, tool_account_id) DO UPDATE
			SET models = COALESCE(EXCLUDED.models, installation_accounts.models),
			    max_slots = EXCLUDED.max_slots,
			    available_slots = EXCLUDED.available_slots,
			    available = EXCLUDED.available,
			    status = EXCLUDED.status,
			    warm = EXCLUDED.warm,
			    measured_at = EXCLUDED.measured_at
		`, ia.InstallationID, ia.ToolAccountID, nullableJSON(ia.Models), ia.MaxSlots, ia.AvailableSlots, ia.Available, nullableText(ia.Status), ia.Warm, ia.MeasuredAt); err != nil {
			return fmt.Errorf("sync installation account (%d, %d): %w", ia.InstallationID, ia.ToolAccountID, err)
		}
		keepIDs = append(keepIDs, ia.ToolAccountID)
	}
	if len(keepIDs) > 0 {
		if _, err := q.Exec(ctx, `
			DELETE FROM installation_accounts
			WHERE installation_id = $1 AND NOT (tool_account_id = ANY($2::bigint[]))
		`, installationID, keepIDs); err != nil {
			return fmt.Errorf("prune installation accounts for installation %d: %w", installationID, err)
		}
	}
	return nil
}

func (r *OrchestrationRepo) ListInstallationAccountsByInstallationIDs(ctx context.Context, installationIDs []int64) (map[int64][]domain.InstallationAccount, error) {
	out := make(map[int64][]domain.InstallationAccount)
	if len(installationIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
		FROM installation_accounts
		WHERE installation_id = ANY($1::bigint[])
		ORDER BY installation_id ASC, tool_account_id ASC
	`, installationIDs)
	if err != nil {
		return nil, fmt.Errorf("list installation accounts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			ia     domain.InstallationAccount
			status *string
		)
		if err := rows.Scan(
			&ia.InstallationID, &ia.ToolAccountID, &ia.Models,
			&ia.MaxSlots, &ia.AvailableSlots, &ia.Available, &status, &ia.Warm, &ia.MeasuredAt,
		); err != nil {
			return nil, fmt.Errorf("scan installation account: %w", err)
		}
		if status != nil {
			ia.Status = *status
		}
		out[ia.InstallationID] = append(out[ia.InstallationID], ia)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installation accounts: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindInstallationByMachineAndTool(ctx context.Context, machineID int64, tool string) (domain.Installation, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out       domain.Installation
		ver       *string
		testedMin *string
		testedMax *string
	)
	err := q.QueryRow(ctx, `
		SELECT i.id, i.machine_id, m.name, i.tool, i.version, i.tool_account_id,
		       i.capabilities, i.measured_at, i.tested_min_version,
		       i.tested_max_version, i.compat_status
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE i.machine_id = $1 AND lower(i.tool) = lower($2)
		LIMIT 1
	`, machineID, tool).Scan(
		&out.ID, &out.MachineID, &out.MachineName, &out.Tool, &ver, &out.ToolAccountID,
		&out.Capabilities, &out.MeasuredAt, &testedMin, &testedMax, &out.CompatStatus,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Installation{}, domain.ErrNotFound
		}
		return domain.Installation{}, fmt.Errorf("find installation %q on machine %d: %w", tool, machineID, err)
	}
	if ver != nil {
		out.Version = *ver
	}
	if testedMin != nil {
		out.TestedMinVersion = *testedMin
	}
	if testedMax != nil {
		out.TestedMaxVersion = *testedMax
	}
	return out, nil
}

func scanInstallations(rows pgx.Rows) ([]domain.Installation, error) {
	out := make([]domain.Installation, 0)
	for rows.Next() {
		var (
			inst      domain.Installation
			ver       *string
			testedMin *string
			testedMax *string
		)
		if err := rows.Scan(
			&inst.ID, &inst.MachineID, &inst.MachineName, &inst.Tool, &ver, &inst.ToolAccountID,
			&inst.Capabilities, &inst.MeasuredAt, &testedMin, &testedMax, &inst.CompatStatus,
		); err != nil {
			return nil, fmt.Errorf("scan installation: %w", err)
		}
		if ver != nil {
			inst.Version = *ver
		}
		if testedMin != nil {
			inst.TestedMinVersion = *testedMin
		}
		if testedMax != nil {
			inst.TestedMaxVersion = *testedMax
		}
		out = append(out, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate installations: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) CreateLaunchThread(ctx context.Context, ownerUserID int64, actor domain.Actor, subject, goal, access string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var creatorAgentID int64
	var creatorSessionID *int64

	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		creatorAgentID = actor.AgentID
		if actor.SessionID > 0 {
			sid := actor.SessionID
			creatorSessionID = &sid
		}
	} else if actor.Kind != domain.ActorOperator {
		return 0, domain.ErrUnauthorized
	} else {
		// Ensure a virtual human agent exists on an interface machine for this user.
		err := q.QueryRow(ctx, `
			SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id ASC LIMIT 1
		`, ownerUserID).Scan(&creatorAgentID)
		if errors.Is(err, pgx.ErrNoRows) {
			var machID int64
			mErr := q.QueryRow(ctx, `
				INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
				VALUES ($1, 'agora', 'application', TRUE, $2)
				ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
				RETURNING id
			`, ownerUserID, now).Scan(&machID)
			if mErr != nil {
				return 0, fmt.Errorf("ensure interface machine for launch thread: %w", mErr)
			}
			login := strings.TrimSpace(actor.UserLogin)
			if len(login) < 2 {
				login = fmt.Sprintf("user-%d", ownerUserID)
			}
			aErr := q.QueryRow(ctx, `
				INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
				VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
				ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
				RETURNING id
			`, machID, login, ownerUserID, now).Scan(&creatorAgentID)
			if aErr != nil {
				return 0, fmt.Errorf("ensure human agent for launch thread: %w", aErr)
			}
		} else if err != nil {
			return 0, fmt.Errorf("lookup human agent for launch thread: %w", err)
		}
	}

	if access != "free" && access != "invitation" {
		access = "invitation"
	}
	var (
		goalReviewedAt *time.Time
		goalReviewedBy any
	)
	if strings.TrimSpace(goal) != "" {
		rev := now.UTC()
		goalReviewedAt = &rev
		if h := strings.TrimSpace(actor.Handle()); h != "" {
			goalReviewedBy = h
		}
	}
	var threadID int64
	err := q.QueryRow(ctx, `
		INSERT INTO threads (
			subject, created_by, created_session, created_at, last_activity_at,
			goal, goal_reviewed_at, goal_reviewed_by, scope, owner_user_id, access
		)
		VALUES ($1, $2, $3, $4, $4, $5, $6, $7, 'personal', $8, $9)
		RETURNING id
	`, subject, creatorAgentID, creatorSessionID, now, nullableText(goal), goalReviewedAt, goalReviewedBy, ownerUserID, access).Scan(&threadID)
	if err != nil {
		return 0, fmt.Errorf("insert launch thread: %w", err)
	}

	if _, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'creator', $4)
	`, threadID, creatorAgentID, creatorSessionID, now); err != nil {
		return 0, fmt.Errorf("insert launch thread creator participant: %w", err)
	}
	return threadID, nil
}

func (r *OrchestrationRepo) PostLaunchBriefMessage(
	ctx context.Context,
	threadID, ownerUserID int64,
	actor domain.Actor,
	brief, summary string,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner *int64
		thTeam  *int64
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("lookup thread %d for launch brief: %w", threadID, err)
	}

	var (
		authorAgentID   int64
		authorSessionID *int64
	)
	if actor.AgentID > 0 {
		authorAgentID = actor.AgentID
		if actor.SessionID > 0 {
			sid := actor.SessionID
			authorSessionID = &sid
		}
	} else if actor.Kind != domain.ActorOperator {
		return 0, domain.ErrUnauthorized
	} else {
		uid := ownerUserID
		if uid <= 0 && thOwner != nil {
			uid = *thOwner
		}
		err := q.QueryRow(ctx, `
			SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain') ORDER BY id ASC LIMIT 1
		`, uid).Scan(&authorAgentID)
		if errors.Is(err, pgx.ErrNoRows) && uid > 0 {
			var machID int64
			mErr := q.QueryRow(ctx, `
				INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
				VALUES ($1, 'agora', 'application', TRUE, $2)
				ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
				RETURNING id
			`, uid, now).Scan(&machID)
			if mErr != nil {
				return 0, fmt.Errorf("ensure interface machine for launch brief: %w", mErr)
			}
			login := strings.TrimSpace(actor.UserLogin)
			if len(login) < 2 {
				login = fmt.Sprintf("user-%d", uid)
			}
			aErr := q.QueryRow(ctx, `
				INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
				VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
				ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
				RETURNING id
			`, machID, login, uid, now).Scan(&authorAgentID)
			if aErr != nil {
				return 0, fmt.Errorf("ensure human agent for launch brief: %w", aErr)
			}
		} else if err != nil {
			return 0, fmt.Errorf("lookup human agent for launch brief: %w", err)
		}
	}
	if authorAgentID <= 0 {
		return 0, nil
	}

	// Reuse an identical brief already posted in this thread by the same requester.
	var existingMsgID int64
	dupErr := q.QueryRow(ctx, `
		SELECT (a.parameters->>'brief_message_id')::bigint
		FROM actions a
		JOIN messages m ON m.id = (a.parameters->>'brief_message_id')::bigint
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.origin_thread_id = $1
		  AND a.parameters ? 'brief_message_id'
		  AND m.author_agent = $2
		  AND COALESCE(m.author_session, 0) = COALESCE($3::bigint, 0)
		  AND m.content = $4
		  AND m.deleted_at IS NULL
		ORDER BY a.id ASC
		LIMIT 1
	`, threadID, authorAgentID, authorSessionID, brief).Scan(&existingMsgID)
	if dupErr == nil && existingMsgID > 0 {
		return existingMsgID, nil
	}

	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			author_agent, author_session, content, summary, created_at
		)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7, $8)
		RETURNING id
	`, threadID, thOwner, thTeam, authorAgentID, authorSessionID, brief, nullableText(summary), now).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert launch brief message: %w", err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return msgID, nil
}

func (r *OrchestrationRepo) PostThreadSystemMessage(
	ctx context.Context,
	threadID int64,
	content, event string,
	eventData []byte,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner    *int64
		thTeam     *int64
		archivedAt *time.Time
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id, archived_at
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("lookup thread %d for system message: %w", threadID, err)
	}
	if archivedAt != nil {
		return 0, nil
	}
	if thTeam != nil {
		var show bool
		if content, eventData, show = domain.TeamThreadSystemLine(event, content, eventData); !show {
			return 0, nil
		}
	}

	var evPtr *string
	if trimmed := strings.TrimSpace(event); trimmed != "" {
		evPtr = &trimmed
	}
	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, threadID, thOwner, thTeam, content, evPtr, nullableJSON(eventData), now).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert system message for thread %d: %w", threadID, err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return msgID, nil
}

func (r *OrchestrationRepo) CreateAction(ctx context.Context, a domain.Action) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	depth := a.Depth
	if depth < 1 {
		depth = 1
	}
	state := a.State
	if state == "" {
		state = domain.ActionStateRequested
	}
	var out domain.Action
	err := q.QueryRow(ctx, `
		INSERT INTO actions (
			type, target_session_id, target_installation_id, target_tool_account_id,
			requester_kind, requester_agent_id, requester_session_id, requester_handle,
			origin_thread_id, parent_action_id, depth, state, parameters, result,
			requested_at, finished_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id, type, target_session_id, target_installation_id, target_tool_account_id,
		          requester_kind, requester_agent_id, requester_session_id, requester_handle,
		          origin_thread_id, parent_action_id, depth, state, parameters, result,
		          requested_at, finished_at
	`, a.Type, a.TargetSessionID, a.TargetInstallationID, a.TargetToolAccountID,
		a.RequesterKind, a.RequesterAgentID, a.RequesterSessionID, a.RequesterHandle,
		a.OriginThreadID, a.ParentActionID, depth, state, nullableJSON(a.Parameters), nullableJSON(a.Result),
		a.RequestedAt, a.FinishedAt).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		return domain.Action{}, fmt.Errorf("create action %q: %w", a.Type, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetActionByID(ctx context.Context, id int64) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		SELECT id, type, target_session_id, target_installation_id, target_tool_account_id,
		       requester_kind, requester_agent_id, requester_session_id, requester_handle,
		       origin_thread_id, parent_action_id, depth, state, parameters, result,
		       requested_at, finished_at
		FROM actions
		WHERE id = $1
	`, id).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("get action %d: %w", id, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetActionOwnership(ctx context.Context, actionID int64) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var machineID, ownerUserID int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(mi.id, ms.id, mp.id, 0),
		       COALESCE(mi.owner_user_id, ms.owner_user_id, mp.owner_user_id, ta.owner_user_id, 0)
		FROM actions a
		LEFT JOIN installations i ON i.id = a.target_installation_id
		LEFT JOIN machines mi ON mi.id = i.machine_id
		LEFT JOIN sessions s ON s.id = a.target_session_id
		LEFT JOIN agents ag ON ag.id = s.agent_id
		LEFT JOIN machines ms ON ms.id = ag.machine_id
		LEFT JOIN machines mp ON (a.parameters ? 'machine_id' AND mp.id = (a.parameters->>'machine_id')::bigint)
		LEFT JOIN tool_accounts ta ON ta.id = a.target_tool_account_id
		WHERE a.id = $1
	`, actionID).Scan(&machineID, &ownerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, domain.ErrNotFound
		}
		return 0, 0, fmt.Errorf("get action %d ownership: %w", actionID, err)
	}
	return machineID, ownerUserID, nil
}

func (r *OrchestrationRepo) ClaimPendingActionsForMachine(ctx context.Context, machineID int64, limit int) ([]domain.Action, error) {
	if limit <= 0 {
		limit = 20
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH candidate AS (
			SELECT a.id
			FROM actions a
			LEFT JOIN installations i ON i.id = a.target_installation_id
			LEFT JOIN sessions s ON s.id = a.target_session_id
			LEFT JOIN agents ag ON ag.id = s.agent_id
			WHERE a.state = 'requested'
			  -- Only claim connector-executable action types; human-lane actions
			  -- such as permission_wait and agora/session.compact must never be
			  -- claimed by a machine connector poll.
			  AND a.type IN (
			      'agora/host.session.spawn', 'launch', 'spawn',
			      'agora/session.terminate', 'terminate',
			      'agora/session.effort.set', 'effort',
			      'agora/host.fs.browse', 'browse'
			  )
			  AND (
			      i.machine_id = $1
			      OR ag.machine_id = $1
			      OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id')::bigint = $1)
			  )
			ORDER BY a.requested_at ASC, a.id ASC
			LIMIT $2
			FOR UPDATE OF a SKIP LOCKED
		)
		UPDATE actions a
		SET state = 'in_progress'
		FROM candidate c
		WHERE a.id = c.id
		RETURNING a.id, a.type, a.target_session_id, a.target_installation_id, a.target_tool_account_id,
		          a.requester_kind, a.requester_agent_id, a.requester_session_id, a.requester_handle,
		          a.origin_thread_id, a.parent_action_id, a.depth, a.state, a.parameters, a.result,
		          a.requested_at, a.finished_at
	`, machineID, limit)
	if err != nil {
		return nil, fmt.Errorf("claim pending actions for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	out := make([]domain.Action, 0)
	for rows.Next() {
		var a domain.Action
		if err := rows.Scan(
			&a.ID, &a.Type, &a.TargetSessionID, &a.TargetInstallationID, &a.TargetToolAccountID,
			&a.RequesterKind, &a.RequesterAgentID, &a.RequesterSessionID, &a.RequesterHandle,
			&a.OriginThreadID, &a.ParentActionID, &a.Depth, &a.State, &a.Parameters, &a.Result,
			&a.RequestedAt, &a.FinishedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claimed action: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed actions: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) CompleteAction(ctx context.Context, actionID int64, state string, result []byte, finishedAt time.Time) (domain.Action, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Action
	err := q.QueryRow(ctx, `
		UPDATE actions
		SET state = $2,
		    result = CASE
		        WHEN actions.result ? 'session_id' AND NOT (COALESCE($3::jsonb, '{}'::jsonb) ? 'session_id')
		        THEN COALESCE($3::jsonb, '{}'::jsonb) || jsonb_build_object('session_id', actions.result->'session_id')
		        ELSE $3::jsonb
		    END,
		    finished_at = $4
		WHERE id = $1
		  AND state IN ('requested', 'in_progress')
		RETURNING id, type, target_session_id, target_installation_id, target_tool_account_id,
		          requester_kind, requester_agent_id, requester_session_id, requester_handle,
		          origin_thread_id, parent_action_id, depth, state, parameters, result,
		          requested_at, finished_at
	`, actionID, state, nullableJSON(result), finishedAt).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrConflict
		}
		return domain.Action{}, fmt.Errorf("complete action %d: %w", actionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindUnattachedSpawnActionBySessionKey(ctx context.Context, machineID int64, sessionKey string) (domain.Action, error) {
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
		  AND a.state IN ('in_progress', 'done')
		  AND a.target_session_id IS NULL
		  AND (a.result IS NULL OR (a.result->>'session_id') IS NULL)
		  AND a.result->>'session_key' = $2
		  AND (
		      i.machine_id = $1
		      OR (a.parameters ? 'machine_id' AND (a.parameters->>'machine_id')::bigint = $1)
		  )
		ORDER BY a.id DESC
		LIMIT 1
	`, machineID, sessionKey).Scan(
		&out.ID, &out.Type, &out.TargetSessionID, &out.TargetInstallationID, &out.TargetToolAccountID,
		&out.RequesterKind, &out.RequesterAgentID, &out.RequesterSessionID, &out.RequesterHandle,
		&out.OriginThreadID, &out.ParentActionID, &out.Depth, &out.State, &out.Parameters, &out.Result,
		&out.RequestedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Action{}, domain.ErrNotFound
		}
		return domain.Action{}, fmt.Errorf("find unattached spawn action for key %q on machine %d: %w", sessionKey, machineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) FindSpawnActionForSession(ctx context.Context, sessionID, machineID int64, sessionKey string) (domain.Action, error) {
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

func (r *OrchestrationRepo) AttachSessionToSpawnAction(ctx context.Context, actionID, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var targetAccountID *int64
	err := q.QueryRow(ctx, `
		UPDATE actions
		SET target_session_id = $2,
		    result = COALESCE(result, '{}'::jsonb) || jsonb_build_object('session_id', $2::bigint)
		WHERE id = $1
		  AND target_session_id IS NULL
		  AND (result IS NULL OR (result->>'session_id') IS NULL)
		RETURNING target_tool_account_id
	`, actionID, sessionID).Scan(&targetAccountID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("attach session %d to spawn action %d: %w", sessionID, actionID, err)
	}
	if targetAccountID != nil && *targetAccountID > 0 {
		if _, err := q.Exec(ctx, `
			UPDATE sessions
			SET tool_account_id = COALESCE(tool_account_id, $2)
			WHERE id = $1
		`, sessionID, *targetAccountID); err != nil {
			return false, fmt.Errorf("record tool account %d on session %d: %w", *targetAccountID, sessionID, err)
		}
	}
	return true, nil
}

func (r *OrchestrationRepo) LinkAvailabilityLiaison(ctx context.Context, availabilityID, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE availabilities
		SET liaison_session_id = $2
		WHERE id = $1
		  AND revoked_at IS NULL
		  AND (
		    liaison_session_id IS NULL
		    OR EXISTS (
		      SELECT 1 FROM sessions s
		      WHERE s.id = availabilities.liaison_session_id
		        AND s.ended_at IS NOT NULL
		    )
		  )
	`, availabilityID, sessionID); err != nil {
		return fmt.Errorf("link availability %d liaison session %d: %w", availabilityID, sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) AutoJoinSpawnedSession(
	ctx context.Context,
	threadID, agentID, sessionID int64,
	addedBy *int64,
	briefMessageID int64,
	systemContent string,
	eventData []byte,
	now time.Time,
) (bool, int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner    *int64
		thTeam     *int64
		archivedAt *time.Time
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id, archived_at
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, 0, nil
		}
		return false, 0, fmt.Errorf("lookup thread %d for auto-join: %w", threadID, err)
	}
	if archivedAt != nil {
		return false, 0, nil
	}

	// Keep reads_from = 0 so the spawned session can read prior thread history.
	// Seed thread_receipts instead to prevent historical push replay while still
	// delivering the launch brief.
	tag, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
		VALUES ($1, $2, $3, 'member', $4, $5, 0)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, threadID, agentID, sessionID, now, addedBy)
	if err != nil {
		return false, 0, fmt.Errorf("insert auto-joined participant for thread %d session %d: %w", threadID, sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return false, 0, nil
	}

	var receiptUpto int64
	if briefMessageID > 0 {
		receiptUpto = briefMessageID - 1
	} else {
		if err := q.QueryRow(ctx, `
			SELECT COALESCE(MAX(id), 0) FROM messages WHERE thread_id = $1
		`, threadID).Scan(&receiptUpto); err != nil {
			return false, 0, fmt.Errorf("lookup max message id for thread %d: %w", threadID, err)
		}
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, 'push')
		ON CONFLICT (session_id, thread_id) DO NOTHING
	`, sessionID, threadID, receiptUpto, now); err != nil {
		return false, 0, fmt.Errorf("seed thread receipt for spawned session %d thread %d: %w", sessionID, threadID, err)
	}

	// Rewind the new session's inbox message cursor just before the brief so
	// the brief itself is delivered while older messages remain skipped.
	if briefMessageID > 0 {
		if _, err := q.Exec(ctx, `
			UPDATE sessions
			SET inbox_msg_cursor = LEAST(inbox_msg_cursor, $2)
			WHERE id = $1
		`, sessionID, receiptUpto); err != nil {
			return false, 0, fmt.Errorf("rewind inbox cursor for spawned session %d: %w", sessionID, err)
		}
	}

	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, 'joined', $5, $6)
		RETURNING id
	`, threadID, thOwner, thTeam, systemContent, nullableJSON(eventData), now).Scan(&msgID); err != nil {
		return false, 0, fmt.Errorf("insert auto-join system message for thread %d: %w", threadID, err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return true, msgID, nil
}

func (r *OrchestrationRepo) CreateHandoff(ctx context.Context, h domain.Handoff) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	state := h.State
	if state == "" {
		state = domain.HandoffStateNote
	}
	triggerKind := h.TriggerKind
	if triggerKind == "" {
		triggerKind = "manual"
	}
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO handoffs (
			session_id, agent_id, state, requester_kind, requester_agent_id,
			requester_session_id, requester_handle, requester_name, owner_user_id,
			parameters, handoff_note, action_id, reason, requested_at, due_at,
			trigger_kind, trigger_context, trigger_threshold
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at
	`, h.SessionID, h.AgentID, state, h.RequesterKind, h.RequesterAgentID,
		h.RequesterSessionID, h.RequesterHandle, nullableText(h.RequesterName), h.OwnerUserID,
		nullableJSON(h.Parameters), nullableText(h.HandoffNote), h.ActionID, nullableText(h.Reason),
		h.RequestedAt, h.DueAt, triggerKind, h.TriggerContext, h.TriggerThreshold).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("create handoff for session %d: %w", h.SessionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetHandoffByID(ctx context.Context, id int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at
		FROM handoffs
		WHERE id = $1
	`, id).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get handoff %d: %w", id, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetActiveHandoffBySession(ctx context.Context, sessionID int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at
		FROM handoffs
		WHERE session_id = $1 AND state IN ('handoff_note', 'launch')
		LIMIT 1
	`, sessionID).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get active handoff for session %d: %w", sessionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) ListHandoffsByOwner(ctx context.Context, ownerUserID int64, includeSeen bool, limit int) ([]domain.Handoff, error) {
	if limit <= 0 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT h.id, h.session_id, h.agent_id, h.state, h.requester_kind, h.requester_agent_id,
		       h.requester_session_id, h.requester_handle, h.requester_name, h.owner_user_id,
		       h.parameters, h.handoff_note, h.action_id, h.successor_session_id, h.end_mode,
		       h.end_action_id, h.reason, h.requested_at, h.due_at, h.deposited_at, h.done_at,
		       h.abandoned_at, h.seen_at, h.trigger_kind, h.trigger_context, h.trigger_threshold,
		       h.wait_ends_at
		FROM handoffs h
		JOIN agents a ON a.id = h.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE (h.owner_user_id = $1 OR m.owner_user_id = $1)
		  AND ($2::boolean OR h.seen_at IS NULL)
		ORDER BY h.requested_at DESC, h.id DESC
		LIMIT $3
	`, ownerUserID, includeSeen, limit)
	if err != nil {
		return nil, fmt.Errorf("list handoffs for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.Handoff, 0)
	for rows.Next() {
		var (
			h       domain.Handoff
			reqName *string
			note    *string
			endMode *string
			reason  *string
		)
		if err := rows.Scan(
			&h.ID, &h.SessionID, &h.AgentID, &h.State, &h.RequesterKind, &h.RequesterAgentID,
			&h.RequesterSessionID, &h.RequesterHandle, &reqName, &h.OwnerUserID,
			&h.Parameters, &note, &h.ActionID, &h.SuccessorSessionID, &endMode,
			&h.EndActionID, &reason, &h.RequestedAt, &h.DueAt, &h.DepositedAt, &h.DoneAt,
			&h.AbandonedAt, &h.SeenAt, &h.TriggerKind, &h.TriggerContext, &h.TriggerThreshold,
			&h.WaitEndsAt,
		); err != nil {
			return nil, fmt.Errorf("scan handoff: %w", err)
		}
		fillHandoffNullables(&h, reqName, note, endMode, reason)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate handoffs: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) MarkHandoffSeen(ctx context.Context, handoffID int64, ownerUserID int64, seenAt time.Time) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		UPDATE handoffs h
		SET seen_at = COALESCE(h.seen_at, $3)
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE h.id = $1
		  AND a.id = h.agent_id
		  AND (h.owner_user_id = $2 OR m.owner_user_id = $2)
		RETURNING h.id, h.session_id, h.agent_id, h.state, h.requester_kind, h.requester_agent_id,
		          h.requester_session_id, h.requester_handle, h.requester_name, h.owner_user_id,
		          h.parameters, h.handoff_note, h.action_id, h.successor_session_id, h.end_mode,
		          h.end_action_id, h.reason, h.requested_at, h.due_at, h.deposited_at, h.done_at,
		          h.abandoned_at, h.seen_at, h.trigger_kind, h.trigger_context, h.trigger_threshold,
		          h.wait_ends_at
	`, handoffID, ownerUserID, seenAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("mark handoff %d seen: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) UpdateHandoffNoteAndLaunch(ctx context.Context, handoffID int64, noteText string, actionID int64, depositedAt time.Time) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	newDueAt := depositedAt.Add(15 * time.Minute)
	err := q.QueryRow(ctx, `
		UPDATE handoffs
		SET state = 'launch',
		    handoff_note = $2,
		    action_id = $3,
		    deposited_at = $4,
		    due_at = $5
		WHERE id = $1 AND state = 'handoff_note'
		RETURNING id, session_id, agent_id, state, requester_kind, requester_agent_id,
		          requester_session_id, requester_handle, requester_name, owner_user_id,
		          parameters, handoff_note, action_id, successor_session_id, end_mode,
		          end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		          abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		          wait_ends_at
	`, handoffID, noteText, actionID, depositedAt, newDueAt).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrConflict
		}
		return domain.Handoff{}, fmt.Errorf("update handoff %d note and launch: %w", handoffID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetHandoffByActionID(ctx context.Context, actionID int64) (domain.Handoff, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out     domain.Handoff
		reqName *string
		note    *string
		endMode *string
		reason  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, session_id, agent_id, state, requester_kind, requester_agent_id,
		       requester_session_id, requester_handle, requester_name, owner_user_id,
		       parameters, handoff_note, action_id, successor_session_id, end_mode,
		       end_action_id, reason, requested_at, due_at, deposited_at, done_at,
		       abandoned_at, seen_at, trigger_kind, trigger_context, trigger_threshold,
		       wait_ends_at
		FROM handoffs
		WHERE action_id = $1
		ORDER BY id DESC
		LIMIT 1
	`, actionID).Scan(
		&out.ID, &out.SessionID, &out.AgentID, &out.State, &out.RequesterKind, &out.RequesterAgentID,
		&out.RequesterSessionID, &out.RequesterHandle, &reqName, &out.OwnerUserID,
		&out.Parameters, &note, &out.ActionID, &out.SuccessorSessionID, &endMode,
		&out.EndActionID, &reason, &out.RequestedAt, &out.DueAt, &out.DepositedAt, &out.DoneAt,
		&out.AbandonedAt, &out.SeenAt, &out.TriggerKind, &out.TriggerContext, &out.TriggerThreshold,
		&out.WaitEndsAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Handoff{}, domain.ErrNotFound
		}
		return domain.Handoff{}, fmt.Errorf("get handoff by action %d: %w", actionID, err)
	}
	fillHandoffNullables(&out, reqName, note, endMode, reason)
	return out, nil
}

func (r *OrchestrationRepo) GetSessionAutoHandoffGuard(ctx context.Context, sessionID int64) (domain.AutoHandoffGuard, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.AutoHandoffGuard
	err := q.QueryRow(ctx, `
		SELECT (s.ended_at IS NOT NULL) AS session_ended,
		       COALESCE(s.auto_successor_excluded, FALSE) AS excluded,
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
		                         li.machine_id = ag.machine_id
		                         OR (la.parameters ? 'machine_id' AND (la.parameters->>'machine_id') ~ '^[0-9]+$' AND (la.parameters->>'machine_id')::bigint = ag.machine_id)
		                     )
		                 )
		                 OR (
		                     la.target_session_id = s.id
		                     AND length(btrim(COALESCE(la.result->>'session_id', ''))) = 0
		                 )
		             )
		       ) AS launched_by_agora,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state IN ('handoff_note', 'launch')
		       ) AS has_active,
		       EXISTS (
		           SELECT 1 FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'done'
		       ) AS already_relayed,
		       EXISTS (
		           SELECT 1 FROM actions a
		           WHERE a.target_session_id = s.id
		             AND a.type IN ('agora/session.terminate', 'terminate')
		             AND a.state IN ('requested', 'in_progress')
		       ) AS has_pending_terminate,
		       (
		           SELECT COUNT(*)::int
		           FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'abandoned' AND h.trigger_kind = 'auto'
		       ) AS abandoned_count,
		       (
		           SELECT MAX(h.abandoned_at)
		           FROM handoffs h
		           WHERE h.session_id = s.id AND h.state = 'abandoned' AND h.trigger_kind = 'auto'
		       ) AS last_abandoned_at,
		       (
		           SELECT MAX(h.requested_at)
		           FROM handoffs h
		           WHERE h.trigger_kind = 'auto'
		       ) AS last_global_auto_at
		FROM sessions s
		JOIN agents ag ON ag.id = s.agent_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&out.SessionEnded,
		&out.AutoSuccessorExcluded,
		&out.LaunchedByAgora,
		&out.HasActiveHandoff,
		&out.AlreadyRelayed,
		&out.HasPendingTerminate,
		&out.AbandonedCount,
		&out.LastAbandonedAt,
		&out.LastGlobalAutoAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AutoHandoffGuard{}, domain.ErrNotFound
		}
		return domain.AutoHandoffGuard{}, fmt.Errorf("get auto handoff guard for session %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) SetSessionAutoSuccessorExcluded(ctx context.Context, sessionID int64, excluded bool) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE sessions
		SET auto_successor_excluded = $2
		WHERE id = $1
	`, sessionID, excluded); err != nil {
		return fmt.Errorf("set auto_successor_excluded for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) InsertSessionBreadcrumb(ctx context.Context, toAgent int64, toSession *int64, kind, line string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	line = domain.TruncateBreadcrumbLine(line)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, kind, line, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, toAgent, toSession, kind, line, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert session breadcrumb: %w", err)
	}
	return id, nil
}

func fillHandoffNullables(h *domain.Handoff, reqName, note, endMode, reason *string) {
	if reqName != nil {
		h.RequesterName = *reqName
	}
	if note != nil {
		h.HandoffNote = *note
	}
	if endMode != nil {
		h.EndMode = *endMode
	}
	if reason != nil {
		h.Reason = *reason
	}
}

// GetLaunchApproval implements ports.LaunchApprovalRepository. Participation
// uses the same rule as MessagingRepo.FindParticipant: an agent-level row, or
// a row bound to the launching session.
func (r *OrchestrationRepo) GetLaunchApproval(ctx context.Context, messageID, launcherAgentID int64, launcherSessionID *int64) (domain.LaunchApproval, error) {
	out := domain.LaunchApproval{MessageID: messageID}
	if messageID <= 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var (
		agentType    *string
		authorUserID *int64
	)
	err := q.QueryRow(ctx, `
		WITH launcher AS (
			SELECT tp.joined_at
			FROM thread_participants tp
			JOIN messages m ON m.id = $1 AND tp.thread_id = m.thread_id
			WHERE tp.agent_id = $2
			  AND (tp.session_id IS NULL OR ($3::bigint IS NOT NULL AND tp.session_id = $3))
		)
		SELECT msg.thread_id, msg.created_at, msg.kind,
		       msg.author_session IS NOT NULL,
		       msg.deleted_at IS NOT NULL OR msg.archived_at IS NOT NULL,
		       msg.withdrawn_at IS NOT NULL,
		       a.agent_type, a.user_id,
		       EXISTS (SELECT 1 FROM launcher),
		       EXISTS (SELECT 1 FROM launcher l WHERE l.joined_at < msg.created_at),
		       EXISTS (SELECT 1 FROM max_level_approvals mla WHERE mla.message_id = msg.id)
		FROM messages msg
		LEFT JOIN agents a ON a.id = msg.author_agent
		WHERE msg.id = $1
	`, messageID, launcherAgentID, launcherSessionID).Scan(
		&out.ThreadID, &out.CreatedAt, &out.Kind, &out.AuthoredBySession,
		&out.Deleted, &out.Withdrawn,
		&agentType, &authorUserID,
		&out.LauncherIsParticipant, &out.LauncherJoinedBefore, &out.AlreadyUsed,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		return out, fmt.Errorf("load launch approval message %d: %w", messageID, err)
	}
	out.Found = true
	out.AuthorIsHuman = agentType != nil && domain.IsHumanAgentType(*agentType)
	if authorUserID != nil {
		out.AuthorUserID = *authorUserID
	}
	return out, nil
}

// ConsumeLaunchApproval implements ports.LaunchApprovalRepository: the
// primary key on max_level_approvals.message_id makes the spend single-use.
func (r *OrchestrationRepo) ConsumeLaunchApproval(ctx context.Context, messageID int64, purpose string, actionID, handoffID, agentID, sessionID *int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		INSERT INTO max_level_approvals (
			message_id, purpose, action_id, handoff_id,
			consumed_by_agent, consumed_by_session, consumed_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (message_id) DO NOTHING
	`, messageID, purpose, actionID, handoffID, agentID, sessionID, now)
	if err != nil {
		return false, fmt.Errorf("consume launch approval message %d: %w", messageID, err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *OrchestrationRepo) IsLiaisonSession(ctx context.Context, sessionID int64) (bool, error) {
	if sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM availabilities WHERE liaison_session_id = $1
		)
	`, sessionID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check liaison session %d: %w", sessionID, err)
	}
	return exists, nil
}

// TakesPartInTeamThread says whether the session is in an open team thread.
func (r *OrchestrationRepo) TakesPartInTeamThread(ctx context.Context, sessionID int64) (bool, error) {
	if sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM thread_participants tp
			JOIN threads t ON t.id = tp.thread_id
			JOIN sessions me ON me.id = $1
			WHERE (tp.session_id = me.id OR (tp.session_id IS NULL AND tp.agent_id = me.agent_id))
			  AND t.scope = 'team'
			  AND t.state = 'open'
			  AND t.archived_at IS NULL
		)
	`, sessionID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check team threads of session %d: %w", sessionID, err)
	}
	return exists, nil
}

func (r *OrchestrationRepo) GetSessionLineage(ctx context.Context, sessionID int64) ([]int64, error) {
	if sessionID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, relaunch_of FROM sessions WHERE id = $1
			UNION
			SELECT s.id, s.relaunch_of FROM sessions s JOIN up u ON s.id = u.relaunch_of
		),
		root AS (
			SELECT id FROM up WHERE relaunch_of IS NULL
			UNION
			SELECT id FROM up WHERE id = $1
		),
		down AS (
			SELECT id, relaunch_of FROM sessions WHERE id IN (SELECT id FROM root)
			UNION
			SELECT s.id, s.relaunch_of FROM sessions s JOIN down d ON s.relaunch_of = d.id
		)
		SELECT DISTINCT id FROM down ORDER BY id ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("get session lineage %d: %w", sessionID, err)
	}
	defer rows.Close()
	out := make([]int64, 0, 2)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan lineage session id: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lineage session ids: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetSessionTerminationState(ctx context.Context, sessionID int64) (domain.SessionTerminationState, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		st      domain.SessionTerminationState
		blocked *string
	)
	err := q.QueryRow(ctx, `
		SELECT delivery_blocked, last_seen_at, ended_at
		FROM sessions
		WHERE id = $1
	`, sessionID).Scan(&blocked, &st.LastSeenAt, &st.EndedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionTerminationState{}, domain.ErrNotFound
		}
		return domain.SessionTerminationState{}, fmt.Errorf("get termination state for session %d: %w", sessionID, err)
	}
	if blocked != nil {
		st.DeliveryBlocked = *blocked
	}
	return st, nil
}

func (r *OrchestrationRepo) RemoveSessionFromOpenThreads(ctx context.Context, sessionID int64) error {
	if sessionID <= 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		DELETE FROM thread_participants tp
		USING threads t
		WHERE tp.thread_id = t.id
		  AND t.state = 'open'
		  AND tp.session_id = $1
		  AND NOT EXISTS (
		      SELECT 1 FROM handoffs h
		      WHERE h.session_id = tp.session_id
		        AND h.state = 'hibernated'
		  )
	`, sessionID); err != nil {
		return fmt.Errorf("remove session %d from open threads: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) ListUserLevelOverrides(ctx context.Context, ownerUserID int64) ([]domain.UserLevelOverride, error) {
	if ownerUserID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT owner_user_id, tool, provider, model_id, rank, updated_at
		FROM user_level_overrides
		WHERE owner_user_id = $1
		ORDER BY tool ASC, provider ASC, model_id ASC
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list user level overrides for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()

	out := make([]domain.UserLevelOverride, 0)
	for rows.Next() {
		var ov domain.UserLevelOverride
		if err := rows.Scan(&ov.OwnerUserID, &ov.Tool, &ov.Provider, &ov.ModelID, &ov.Rank, &ov.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan user level override: %w", err)
		}
		out = append(out, ov)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level overrides: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error) {
	out := make(map[int64][]domain.UserLevelOverride)
	if len(ownerUserIDs) == 0 {
		return out, nil
	}
	seen := make(map[int64]struct{}, len(ownerUserIDs))
	uniq := make([]int64, 0, len(ownerUserIDs))
	for _, id := range ownerUserIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT owner_user_id, tool, provider, model_id, rank, updated_at
		FROM user_level_overrides
		WHERE owner_user_id = ANY($1::bigint[])
		ORDER BY owner_user_id ASC, tool ASC, provider ASC, model_id ASC
	`, uniq)
	if err != nil {
		return nil, fmt.Errorf("list user level overrides by owners: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var ov domain.UserLevelOverride
		if err := rows.Scan(&ov.OwnerUserID, &ov.Tool, &ov.Provider, &ov.ModelID, &ov.Rank, &ov.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan user level override: %w", err)
		}
		out[ov.OwnerUserID] = append(out[ov.OwnerUserID], ov)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user level overrides by owners: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) UpsertUserLevelOverrides(ctx context.Context, ownerUserID int64, overrides []domain.UserLevelOverride, resetKeys [][3]string, now time.Time) error {
	if ownerUserID <= 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	for _, key := range resetKeys {
		if _, err := q.Exec(ctx, `
			DELETE FROM user_level_overrides
			WHERE owner_user_id = $1 AND tool = $2 AND provider = $3 AND model_id = $4
		`, ownerUserID, key[0], key[1], key[2]); err != nil {
			return fmt.Errorf("delete user level override (%s, %s, %s): %w", key[0], key[1], key[2], err)
		}
	}
	for _, ov := range overrides {
		prov := strings.ToLower(strings.TrimSpace(ov.Provider))
		if _, err := q.Exec(ctx, `
			INSERT INTO user_level_overrides (owner_user_id, tool, provider, model_id, rank, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (owner_user_id, tool, provider, model_id) DO UPDATE
			SET rank = EXCLUDED.rank,
			    updated_at = EXCLUDED.updated_at
		`, ownerUserID, ov.Tool, prov, ov.ModelID, ov.Rank, now.UTC()); err != nil {
			return fmt.Errorf("upsert user level override (%s, %s, %s, %d): %w", ov.Tool, prov, ov.ModelID, ov.Rank, err)
		}
	}
	return nil
}

func (r *OrchestrationRepo) RecordArbitrationDecision(ctx context.Context, entry domain.ArbitrationAuditEntry) error {
	if entry.OwnerUserID <= 0 || r.pool == nil {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	snap := entry.QuotaSnapshot
	if len(snap) == 0 {
		snap = []byte("{}")
	}
	_, err := q.Exec(ctx, `
		INSERT INTO arbitration_audit_log (
			owner_user_id, kind, requested_level, chosen_tool, chosen_model,
			account_provider, reason, quota_snapshot
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
	`,
		entry.OwnerUserID,
		strings.TrimSpace(entry.Kind),
		strings.TrimSpace(entry.RequestedLevel),
		strings.TrimSpace(entry.ChosenTool),
		strings.TrimSpace(entry.ChosenModel),
		strings.TrimSpace(entry.AccountProvider),
		strings.TrimSpace(entry.Reason),
		string(snap),
	)
	if err != nil {
		return fmt.Errorf("record arbitration decision: %w", err)
	}
	return nil
}

// FailSpawnAction marks a spawn failed even after it was reported done: its
// first turn failed. False when it had already failed.
func (r *OrchestrationRepo) FailSpawnAction(ctx context.Context, actionID int64, result []byte, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE actions
		SET state = 'failed',
		    result = COALESCE(result, '{}'::jsonb) || $2::jsonb,
		    finished_at = $3
		WHERE id = $1
		  AND type IN ('agora/host.session.spawn', 'launch')
		  AND state IN ('requested', 'in_progress', 'done')
	`, actionID, result, now)
	if err != nil {
		return false, fmt.Errorf("fail spawn action %d: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// SessionHasWritten reports whether a session has written a message.
func (r *OrchestrationRepo) SessionHasWritten(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var written bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM messages WHERE author_session = $1 AND kind <> 'system')
	`, sessionID).Scan(&written); err != nil {
		return false, fmt.Errorf("messages of session %d: %w", sessionID, err)
	}
	return written, nil
}

// ThreadForWakeFailure returns the open thread that last moved among those of
// a session, or 0 when it has none or when one of them already says that the
// session cannot be woken and it has not written anywhere since.
func (r *OrchestrationRepo) ThreadForWakeFailure(ctx context.Context, sessionID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var threadID int64
	err := q.QueryRow(ctx, `
		SELECT t.id
		FROM threads t
		JOIN thread_participants tp ON tp.thread_id = t.id AND tp.session_id = $1
		WHERE t.state = 'open' AND t.archived_at IS NULL
		  AND NOT EXISTS (
		      SELECT 1
		      FROM thread_participants mine
		      JOIN messages f ON f.thread_id = mine.thread_id
		      WHERE mine.session_id = $1
		        AND f.event = 'invited'
		        AND f.event_data->>'by' = 'wake_failed'
		        AND f.event_data->>'session_id' = ($1::bigint)::text
		        AND NOT EXISTS (
		            SELECT 1 FROM messages m
		            WHERE m.author_session = $1 AND m.created_at > f.created_at
		        )
		  )
		ORDER BY t.last_activity_at DESC NULLS LAST, t.id DESC
		LIMIT 1
	`, sessionID).Scan(&threadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("thread for wake failure of session %d: %w", sessionID, err)
	}
	return threadID, nil
}
