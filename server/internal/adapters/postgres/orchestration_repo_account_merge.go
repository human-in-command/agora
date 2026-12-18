package postgres

// Default tool account merge (#1063): the rows that point at a default account
// move to the identified one in the caller's transaction, then the empty
// default account goes away.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.AccountMergeRepository = (*OrchestrationRepo)(nil)

func (r *OrchestrationRepo) ListAccountMergeFacts(ctx context.Context, ownerUserID int64, provider string) ([]domain.AccountMergeFacts, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT ta.id, ta.key,
		       EXISTS (
		           SELECT 1
		           FROM installations i
		           JOIN machines m ON m.id = i.machine_id
		           WHERE m.retired_at IS NULL
		             AND (i.tool_account_id = ta.id
		                  OR EXISTS (SELECT 1 FROM installation_accounts ia
		                             WHERE ia.installation_id = i.id AND ia.tool_account_id = ta.id))
		       ) AS carried
		FROM tool_accounts ta
		WHERE ta.owner_user_id = $1 AND lower(ta.provider) = lower($2)
		ORDER BY ta.id ASC
	`, ownerUserID, provider)
	if err != nil {
		return nil, fmt.Errorf("list account merge facts: %w", err)
	}
	defer rows.Close()
	var out []domain.AccountMergeFacts
	for rows.Next() {
		var f domain.AccountMergeFacts
		if err := rows.Scan(&f.ID, &f.Key, &f.Carried); err != nil {
			return nil, fmt.Errorf("scan account merge facts: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate account merge facts: %w", err)
	}
	return out, nil
}

func (r *OrchestrationRepo) listAccountChoices(ctx context.Context, accountID int64) ([]domain.AccountChoice, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `SELECT kind, state FROM tool_account_choices WHERE tool_account_id = $1 ORDER BY kind`, accountID)
	if err != nil {
		return nil, fmt.Errorf("list marks of account %d: %w", accountID, err)
	}
	defer rows.Close()
	var out []domain.AccountChoice
	for rows.Next() {
		var c domain.AccountChoice
		if err := rows.Scan(&c.Kind, &c.State); err != nil {
			return nil, fmt.Errorf("scan mark: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *OrchestrationRepo) MergeDefaultAccount(ctx context.Context, p ports.MergeDefaultAccountParams) ([]domain.AccountChoice, error) {
	ghostMarks, err := r.listAccountChoices(ctx, p.GhostID)
	if err != nil {
		return nil, err
	}
	targetMarks, err := r.listAccountChoices(ctx, p.TargetID)
	if err != nil {
		return nil, err
	}
	copied, discarded := domain.MergeAccountChoices(ghostMarks, targetMarks)
	steps := []func(context.Context, ports.MergeDefaultAccountParams, []domain.AccountChoice) error{
		r.mergeMarks, r.mergeReferences, r.mergeInstallationAccounts,
		r.mergeQuotas, r.mergeSettings, r.mergeAliases,
	}
	for _, step := range steps {
		if err := step(ctx, p, copied); err != nil {
			return nil, err
		}
	}
	if _, err := QuerierFromContext(ctx, r.pool).Exec(ctx,
		`DELETE FROM tool_accounts WHERE id = $1 AND owner_user_id = $2`, p.GhostID, p.OwnerUserID); err != nil {
		return nil, fmt.Errorf("delete merged account %d: %w", p.GhostID, err)
	}
	return discarded, nil
}

func (r *OrchestrationRepo) mergeMarks(ctx context.Context, p ports.MergeDefaultAccountParams, copied []domain.AccountChoice) error {
	kinds := make([]string, 0, len(copied))
	for _, c := range copied {
		kinds = append(kinds, c.Kind)
	}
	_, err := QuerierFromContext(ctx, r.pool).Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by)
		SELECT $2, kind, state, decided_at, decided_by
		FROM tool_account_choices
		WHERE tool_account_id = $1 AND kind = ANY($3::text[])
		ON CONFLICT (tool_account_id, kind) DO NOTHING
	`, p.GhostID, p.TargetID, kinds)
	if err != nil {
		return fmt.Errorf("move marks to account %d: %w", p.TargetID, err)
	}
	return nil
}

func (r *OrchestrationRepo) mergeReferences(ctx context.Context, p ports.MergeDefaultAccountParams, _ []domain.AccountChoice) error {
	q := QuerierFromContext(ctx, r.pool)
	for _, stmt := range []string{
		`UPDATE sessions SET tool_account_id = $2 WHERE tool_account_id = $1`,
		`UPDATE actions SET target_tool_account_id = $2 WHERE target_tool_account_id = $1`,
		`UPDATE installations SET tool_account_id = $2 WHERE tool_account_id = $1`,
		`UPDATE quota_history SET tool_account_id = $2 WHERE tool_account_id = $1`,
		`UPDATE tool_account_aliases SET tool_account_id = $2 WHERE tool_account_id = $1`,
	} {
		if _, err := q.Exec(ctx, stmt, p.GhostID, p.TargetID); err != nil {
			return fmt.Errorf("move references to account %d: %w", p.TargetID, err)
		}
	}
	return nil
}

func (r *OrchestrationRepo) mergeInstallationAccounts(ctx context.Context, p ports.MergeDefaultAccountParams, _ []domain.AccountChoice) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		INSERT INTO installation_accounts (
			installation_id, tool_account_id, models, max_slots, available_slots, available, status, warm, measured_at
		)
		SELECT installation_id, $2, models, max_slots, available_slots, available, status, warm, measured_at
		FROM installation_accounts WHERE tool_account_id = $1
		ON CONFLICT (installation_id, tool_account_id) DO NOTHING
	`, p.GhostID, p.TargetID); err != nil {
		return fmt.Errorf("move installation accounts to account %d: %w", p.TargetID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM installation_accounts WHERE tool_account_id = $1`, p.GhostID); err != nil {
		return fmt.Errorf("drop merged installation accounts: %w", err)
	}
	return nil
}

// mergeQuotas keeps, for a window both accounts measure, the most recent
// measurement; the other windows move as they are.
func (r *OrchestrationRepo) mergeQuotas(ctx context.Context, p ports.MergeDefaultAccountParams, _ []domain.AccountChoice) error {
	q := QuerierFromContext(ctx, r.pool)
	for _, stmt := range []string{
		`UPDATE quotas t
		 SET utilization = g.utilization, resets_at = g.resets_at, measured_at = g.measured_at,
		     source = g.source, reliability = g.reliability, machine = g.machine
		 FROM quotas g
		 WHERE g.tool_account_id = $1 AND t.tool_account_id = $2
		   AND t.scope = g.scope AND t.window_name = g.window_name
		   AND g.measured_at > t.measured_at`,
		`DELETE FROM quotas g
		 WHERE g.tool_account_id = $1
		   AND EXISTS (SELECT 1 FROM quotas t
		               WHERE t.tool_account_id = $2 AND t.scope = g.scope AND t.window_name = g.window_name)`,
		`UPDATE quotas SET tool_account_id = $2 WHERE tool_account_id = $1`,
	} {
		if _, err := q.Exec(ctx, stmt, p.GhostID, p.TargetID); err != nil {
			return fmt.Errorf("move quotas to account %d: %w", p.TargetID, err)
		}
	}
	return nil
}

// mergeSettings: the operator settings of the ghost follow when the target has
// none (a billing tier override and its date go together).
func (r *OrchestrationRepo) mergeSettings(ctx context.Context, p ports.MergeDefaultAccountParams, _ []domain.AccountChoice) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE tool_accounts t
		SET billing_tier_override = g.billing_tier_override,
		    billing_tier_override_at = g.billing_tier_override_at
		FROM tool_accounts g
		WHERE g.id = $1 AND t.id = $2
		  AND t.billing_tier_override IS NULL AND g.billing_tier_override IS NOT NULL
	`, p.GhostID, p.TargetID); err != nil {
		return fmt.Errorf("move billing tier override to account %d: %w", p.TargetID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE tool_accounts t
		SET preferred_tool = g.preferred_tool
		FROM tool_accounts g
		WHERE g.id = $1 AND t.id = $2
		  AND t.preferred_tool IS NULL AND g.preferred_tool IS NOT NULL
	`, p.GhostID, p.TargetID); err != nil {
		return fmt.Errorf("move preferred tool to account %d: %w", p.TargetID, err)
	}
	return nil
}

// mergeAliases records the automatic alias, so that the next keyless report
// reaches the identified account instead of reviving the default one. An alias
// an operator wrote for this key stays as it is.
func (r *OrchestrationRepo) mergeAliases(ctx context.Context, p ports.MergeDefaultAccountParams, _ []domain.AccountChoice) error {
	_, err := QuerierFromContext(ctx, r.pool).Exec(ctx, `
		INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, set_at, set_by_user, origin)
		VALUES ($1, $2, $3,
		        COALESCE((SELECT m.name FROM installations i JOIN machines m ON m.id = i.machine_id
		                  WHERE i.tool_account_id = $3 ORDER BY i.id LIMIT 1), 'odea'),
		        $4, 'odea', $5)
		ON CONFLICT (owner_user_id, key) DO UPDATE
		SET tool_account_id = EXCLUDED.tool_account_id, machine = EXCLUDED.machine, set_at = EXCLUDED.set_at
		WHERE tool_account_aliases.origin = $5
	`, p.OwnerUserID, p.GhostKey, p.TargetID, p.Now, domain.AliasOriginAuto)
	if err != nil {
		return fmt.Errorf("record automatic alias for %q: %w", p.GhostKey, err)
	}
	return nil
}

// aliasedToolAccount: the account a report for key is redirected to, when the
// key carries an alias that still applies (domain.AliasApplies). The caller
// writes nothing for the redirected key: the identified account keeps its own
// label, type and tier.
func (r *OrchestrationRepo) aliasedToolAccount(ctx context.Context, ownerUserID int64, key string) (domain.ToolAccount, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		targetID   int64
		origin     string
		provider   string
		identified int
	)
	err := q.QueryRow(ctx, `
		SELECT a.tool_account_id, a.origin, ta.provider,
		       (SELECT count(*) FROM tool_accounts x
		        WHERE x.owner_user_id = a.owner_user_id AND lower(x.provider) = lower(ta.provider)
		          AND lower(x.key) <> lower(ta.provider) || ':default')
		FROM tool_account_aliases a
		JOIN tool_accounts ta ON ta.id = a.tool_account_id
		WHERE a.owner_user_id = $1 AND a.key = $2
	`, ownerUserID, key).Scan(&targetID, &origin, &provider, &identified)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ToolAccount{}, false, nil
	}
	if err != nil {
		return domain.ToolAccount{}, false, fmt.Errorf("read alias of %q: %w", key, err)
	}
	if !domain.AliasApplies(origin, identified) {
		return domain.ToolAccount{}, false, nil
	}
	acc, err := r.GetToolAccountByID(ctx, targetID)
	if err != nil {
		return domain.ToolAccount{}, false, err
	}
	return acc, true, nil
}

// GetToolAccountByID reads one tool account row.
func (r *OrchestrationRepo) GetToolAccountByID(ctx context.Context, id int64) (domain.ToolAccount, error) {
	var (
		out                 domain.ToolAccount
		billingTier         string
		billingTierOverride *string
		preferredTool       *string
	)
	err := QuerierFromContext(ctx, r.pool).QueryRow(ctx, `
		SELECT id, owner_user_id, provider, label, type, billing_tier, billing_tier_override,
		       billing_tier_override_at, preferred_tool, capabilities, key, created_at
		FROM tool_accounts WHERE id = $1
	`, id).Scan(&out.ID, &out.OwnerUserID, &out.Provider, &out.Label, &out.Type, &billingTier,
		&billingTierOverride, &out.BillingTierOverrideAt, &preferredTool, &out.Capabilities, &out.Key, &out.CreatedAt)
	if err != nil {
		return domain.ToolAccount{}, fmt.Errorf("read tool account %d: %w", id, err)
	}
	out.BillingTier = domain.NormalizeBillingTier(domain.BillingTier(billingTier), out.Type)
	if billingTierOverride != nil {
		out.BillingTierOverride = domain.BillingTier(strings.ToLower(strings.TrimSpace(*billingTierOverride)))
	}
	if preferredTool != nil {
		out.PreferredTool = *preferredTool
	}
	return out, nil
}
