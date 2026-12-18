package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// soleProviderAccount: the owner's only account of the provider, when there is
// exactly one. A keyless report is bound to it; with several accounts nothing
// is guessed and the report falls back to the default key.
func (s *OrchestrationService) soleProviderAccount(txCtx context.Context, ownerUserID int64, provider string) (domain.ToolAccount, bool) {
	facts, err := s.repo.ListAccountMergeFacts(txCtx, ownerUserID, provider)
	if err != nil {
		return domain.ToolAccount{}, false
	}
	id, ok := domain.SoleAccountID(facts)
	if !ok {
		return domain.ToolAccount{}, false
	}
	acc, err := s.repo.GetToolAccountByID(txCtx, id)
	if err != nil {
		return domain.ToolAccount{}, false
	}
	return acc, true
}

// reconcileDefaultAccount folds the provider's default account into its only
// identified account when the pure rule allows it (domain.PlanDefaultAccountMerge).
// It runs in the transaction of the report that may have freed the default
// account, so that nothing is left half merged.
func (s *OrchestrationService) reconcileDefaultAccount(txCtx context.Context, ownerUserID int64, provider string, now time.Time) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" || ownerUserID <= 0 {
		return nil
	}
	facts, err := s.repo.ListAccountMergeFacts(txCtx, ownerUserID, provider)
	if err != nil {
		return err
	}
	plan, ok := domain.PlanDefaultAccountMerge(provider, facts)
	if !ok {
		return nil
	}
	discarded, err := s.repo.MergeDefaultAccount(txCtx, ports.MergeDefaultAccountParams{
		OwnerUserID: ownerUserID,
		GhostID:     plan.GhostID,
		GhostKey:    domain.DefaultAccountKey(provider),
		TargetID:    plan.TargetID,
		Now:         now,
	})
	if err != nil {
		return err
	}
	return s.recordDefaultAccountMerge(txCtx, ownerUserID, provider, plan, discarded, now)
}

func (s *OrchestrationService) recordDefaultAccountMerge(txCtx context.Context, ownerUserID int64, provider string, plan domain.AccountMergePlan, discarded []domain.AccountChoice, now time.Time) error {
	marks := make([]map[string]string, 0, len(discarded))
	for _, c := range discarded {
		marks = append(marks, map[string]string{"kind": c.Kind, "state": c.State})
	}
	details, err := json.Marshal(map[string]any{
		"provider":          provider,
		"merged_account_id": plan.GhostID,
		"set_aside_marks":   marks,
	})
	if err != nil {
		return err
	}
	targetID := plan.TargetID
	return s.repo.RecordAuditLog(txCtx, domain.AuditLogEntry{
		At:               now,
		ActorKind:        "service",
		OnBehalfOfUserID: &ownerUserID,
		Action:           "tool_account.default_merged",
		ObjectType:       "tool_account",
		ObjectID:         &targetID,
		Details:          details,
	})
}

// installationProviders: the providers an installation report names, whether
// through accounts[] or the legacy provider field, or the tool's own provider.
func installationProviders(item InstallationItemInput, tool string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			p = domain.ProviderOfTool(tool)
		}
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, a := range item.Accounts {
		add(a.Provider)
	}
	if len(item.Accounts) == 0 {
		add(item.Provider)
	}
	return out
}

// reconcileInstallationProviders: an installation report may free a default
// account (its machine now reports a real key), so each provider it names is
// reconciled once the report is stored.
func (s *OrchestrationService) reconcileInstallationProviders(txCtx context.Context, ownerUserID int64, item InstallationItemInput, tool string, now time.Time) error {
	for _, p := range installationProviders(item, tool) {
		if err := s.reconcileDefaultAccount(txCtx, ownerUserID, p, now); err != nil {
			return err
		}
	}
	return nil
}
