package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.ToolAccountActionsRepository = (*UIRepo)(nil)

func (r *UIRepo) GetToolAccountKeyAndProvider(ctx context.Context, accountID, ownerUserID int64) (string, string, error) {
	var key, provider string
	err := r.q(ctx).QueryRow(ctx, `
		SELECT key, provider
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, ownerUserID).Scan(&key, &provider)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", domain.ErrNotFound
		}
		return "", "", fmt.Errorf("get tool account key and provider %d: %w", accountID, err)
	}
	return key, provider, nil
}

func (r *UIRepo) GetToolAccountProvider(ctx context.Context, accountID, ownerUserID int64) (string, error) {
	var provider string
	err := r.q(ctx).QueryRow(ctx, `
		SELECT provider
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, ownerUserID).Scan(&provider)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domain.ErrNotFound
		}
		return "", fmt.Errorf("get tool account provider %d: %w", accountID, err)
	}
	return provider, nil
}

func (r *UIRepo) AttachToolAccountAlias(ctx context.Context, params ports.AttachToolAccountParams) (string, error) {
	machineName := "ui"
	var instMach string
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT m.name
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		WHERE i.tool_account_id = $1 AND m.owner_user_id = $2
		ORDER BY i.id ASC
		LIMIT 1
	`, params.SourceAccountID, params.OwnerUserID).Scan(&instMach); err == nil && strings.TrimSpace(instMach) != "" {
		machineName = strings.TrimSpace(instMach)
	}
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, set_at, set_by_user)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (owner_user_id, key) DO UPDATE
		SET tool_account_id = EXCLUDED.tool_account_id,
		    machine = EXCLUDED.machine,
		    set_at = EXCLUDED.set_at,
		    set_by_user = EXCLUDED.set_by_user
	`, params.OwnerUserID, params.SourceKey, params.TargetAccountID, machineName, params.SetAt, params.SetByUser)
	if err != nil {
		return "", fmt.Errorf("attach tool account: %w", err)
	}
	// Best-effort sync of installations pointing to the source account; the alias
	// record above is the authoritative mapping.
	_, _ = r.q(ctx).Exec(ctx, `
		UPDATE installations
		SET tool_account_id = $1
		WHERE tool_account_id = $2
	`, params.TargetAccountID, params.SourceAccountID)
	return machineName, nil
}

func (r *UIRepo) DetachToolAccountAlias(ctx context.Context, ownerUserID, accountID int64, machine string) error {
	_, err := r.q(ctx).Exec(ctx, `
		DELETE FROM tool_account_aliases
		WHERE owner_user_id = $1 AND tool_account_id = $2 AND machine = $3
	`, ownerUserID, accountID, machine)
	if err != nil {
		return fmt.Errorf("detach tool account: %w", err)
	}
	return nil
}

func (r *UIRepo) ToolAccountExists(ctx context.Context, accountID, ownerUserID int64) (bool, error) {
	var exists bool
	err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM tool_accounts WHERE id = $1 AND owner_user_id = $2)
	`, accountID, ownerUserID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check tool account exists %d: %w", accountID, err)
	}
	return exists, nil
}

func (r *UIRepo) SetToolAccountChoice(ctx context.Context, accountID int64, kind, state string, decidedAt time.Time, decidedBy string) error {
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (tool_account_id, kind)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by
	`, accountID, kind, state, decidedAt, decidedBy)
	if err != nil {
		return fmt.Errorf("set tool account %s: %w", kind, err)
	}
	return nil
}

func (r *UIRepo) GetToolAccountCandidate(ctx context.Context, accountID, ownerUserID int64) (domain.ToolAccount, error) {
	var candidate domain.ToolAccount
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, owner_user_id, provider, label, type, key
		FROM tool_accounts
		WHERE id = $1 AND owner_user_id = $2
	`, accountID, ownerUserID).Scan(
		&candidate.ID,
		&candidate.OwnerUserID,
		&candidate.Provider,
		&candidate.Label,
		&candidate.Type,
		&candidate.Key,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ToolAccount{}, domain.ErrNotFound
		}
		return domain.ToolAccount{}, fmt.Errorf("get tool account candidate %d: %w", accountID, err)
	}
	return candidate, nil
}

func (r *UIRepo) ListParallelToolAccounts(ctx context.Context, ownerUserID, excludeAccountID int64, normTool string) ([]domain.ToolAccount, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT DISTINCT ta.id, ta.provider, ta.label, ta.key
		FROM tool_accounts ta
		WHERE ta.owner_user_id = $1
		  AND ta.id <> $2
		  AND (
		    lower(COALESCE(ta.preferred_tool, '')) = lower($3)
		    OR EXISTS (
		      SELECT 1
		      FROM installation_accounts ia
		      JOIN installations i ON i.id = ia.installation_id
		      JOIN machines m ON m.id = i.machine_id
		      WHERE ia.tool_account_id = ta.id
		        AND m.owner_user_id = $1
		        AND m.retired_at IS NULL
		        AND lower(i.tool) = lower($3)
		    )
		    OR EXISTS (
		      SELECT 1
		      FROM installations i
		      JOIN machines m ON m.id = i.machine_id
		      WHERE i.tool_account_id = ta.id
		        AND m.owner_user_id = $1
		        AND m.retired_at IS NULL
		        AND lower(i.tool) = lower($3)
		    )
		  )
		ORDER BY ta.id ASC
	`, ownerUserID, excludeAccountID, normTool)
	if err != nil {
		return nil, fmt.Errorf("check parallel accounts for tool %q: %w", normTool, err)
	}
	defer rows.Close()

	var existing []domain.ToolAccount
	for rows.Next() {
		var acc domain.ToolAccount
		if err := rows.Scan(&acc.ID, &acc.Provider, &acc.Label, &acc.Key); err != nil {
			return nil, fmt.Errorf("scan parallel tool account: %w", err)
		}
		existing = append(existing, acc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate parallel tool accounts: %w", err)
	}
	return existing, nil
}

func (r *UIRepo) UpdateToolAccountPreferredTool(ctx context.Context, accountID, ownerUserID int64, preferredTool string) error {
	var prefParam any
	if preferredTool != "" {
		prefParam = preferredTool
	}
	_, err := r.q(ctx).Exec(ctx, `
		UPDATE tool_accounts
		SET preferred_tool = $1
		WHERE id = $2 AND owner_user_id = $3
	`, prefParam, accountID, ownerUserID)
	if err != nil {
		return fmt.Errorf("set tool account preferred_tool: %w", err)
	}
	return nil
}

func (r *UIRepo) SetToolAccountBillingTier(ctx context.Context, params ports.SetToolAccountBillingTierParams) (ports.SetToolAccountBillingTierResult, error) {
	var res ports.SetToolAccountBillingTierResult
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		var (
			provider, label, accType, detectedRaw string
			prevOverride                          *string
		)
		err := r.q(txCtx).QueryRow(txCtx, `
			SELECT provider, label, type, billing_tier, billing_tier_override
			FROM tool_accounts
			WHERE id = $1 AND owner_user_id = $2
		`, params.AccountID, params.OwnerUserID).Scan(&provider, &label, &accType, &detectedRaw, &prevOverride)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("load tool account for billing_tier_override: %w", err)
		}

		if ref := domain.CheckBillingTierOverride(domain.BillingTier(detectedRaw), accType, params.NextOverride); ref != nil {
			return ref
		}

		var (
			overrideParam   any
			overrideAtParam any
			overrideAtPtr   *time.Time
		)
		if params.NextOverride != "" {
			overrideParam = string(params.NextOverride)
			overrideAtParam = params.Now
			overrideAt := params.Now
			overrideAtPtr = &overrideAt
		}
		if _, err := r.q(txCtx).Exec(txCtx, `
			UPDATE tool_accounts
			SET billing_tier_override = $1,
			    billing_tier_override_at = $2
			WHERE id = $3 AND owner_user_id = $4
		`, overrideParam, overrideAtParam, params.AccountID, params.OwnerUserID); err != nil {
			return fmt.Errorf("update tool account billing_tier_override: %w", err)
		}

		detected := domain.NormalizeBillingTier(domain.BillingTier(detectedRaw), accType)
		effective := domain.EffectiveBillingTier(detected, params.NextOverride)

		if err := r.insertBillingTierAuditLog(txCtx, params, provider, label, detected, prevOverride, effective); err != nil {
			return err
		}

		res = ports.SetToolAccountBillingTierResult{
			AccountID:     params.AccountID,
			DetectedTier:  detected,
			Override:      params.NextOverride,
			EffectiveTier: effective,
			OverrideAt:    overrideAtPtr,
		}
		return nil
	})
	return res, err
}

func (r *UIRepo) insertBillingTierAuditLog(
	ctx context.Context,
	params ports.SetToolAccountBillingTierParams,
	provider, label string,
	detected domain.BillingTier,
	prevOverride *string,
	effective domain.BillingTier,
) error {
	var prevVal any
	if prevOverride != nil && strings.TrimSpace(*prevOverride) != "" {
		prevVal = *prevOverride
	}
	var overrideVal any
	if params.NextOverride != "" {
		overrideVal = string(params.NextOverride)
	}
	rawDetails, err := json.Marshal(map[string]any{
		"provider":       provider,
		"label":          label,
		"detected_tier":  string(detected),
		"previous":       prevVal,
		"override":       overrideVal,
		"effective_tier": string(effective),
	})
	if err != nil {
		return fmt.Errorf("marshal audit details: %w", err)
	}
	actorKind := "system"
	var actorUserID *int64
	if params.OwnerUserID > 0 {
		actorKind = "user"
		uid := params.OwnerUserID
		actorUserID = &uid
	}
	if _, err := r.q(ctx).Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, actor_user_id, action, object_type, object_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, params.Now, actorKind, actorUserID, "tool_account.billing_tier_override", "tool_account", &params.AccountID, rawDetails); err != nil {
		return fmt.Errorf("audit tool account billing_tier_override: %w", err)
	}
	return nil
}

func (r *UIRepo) SetProviderSuspendedChoice(ctx context.Context, params ports.SetProviderSuspendedParams) error {
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by, switches_sessions)
		SELECT ta.id, 'suspended', $3::text, $4, $5,
		       $3::text = 'confirmed' AND NOT EXISTS (
		           SELECT 1
		           FROM tool_account_choices old
		           JOIN tool_accounts oa ON oa.id = old.tool_account_id
		           WHERE oa.owner_user_id = $1 AND lower(oa.provider) = lower($2)
		             AND old.kind = 'suspended' AND old.state = 'confirmed'
		             AND NOT old.switches_sessions
		       )
		FROM tool_accounts ta
		WHERE ta.owner_user_id = $1 AND lower(ta.provider) = lower($2)
		ON CONFLICT (tool_account_id, kind)
		DO UPDATE SET state = EXCLUDED.state, decided_at = EXCLUDED.decided_at, decided_by = EXCLUDED.decided_by,
		              switches_sessions = EXCLUDED.switches_sessions
		WHERE tool_account_choices.state <> EXCLUDED.state
	`, params.OwnerUserID, params.Provider, params.State, params.DecidedAt, params.DecidedBy)
	if err != nil {
		return fmt.Errorf("set provider suspended: %w", err)
	}
	return nil
}
