package app

import (
	"context"

	"agora/server/internal/domain"
)

// boardExcludingTried builds the arbitration board with a retry chain's tried list
// applied (#1007): the installations without the tried account links, then the
// models no remaining account can serve. The board itself keeps every account, so
// billing tiers and quotas stay correct.
func (s *OrchestrationService) boardExcludingTried(ctx context.Context, ownerUserID int64, installations []domain.Installation, exclude []domain.TriedAttempt) (*arbitrationBoard, error) {
	filtered := domain.FilterInstallationsForTried(installations, exclude)
	board, err := s.loadArbitrationBoardWithAccounts(ctx, ownerUserID, filtered, nil)
	if err != nil {
		return nil, err
	}
	// A model stays only if an installation of this machine is still linked to a
	// remaining account of its provider.
	board.models = domain.FilterModelsForTried(board.models, board.toolAccounts, filtered, exclude)
	// In a chain, a subscription known to be empty counts as refused (#1007): its
	// models leave the board, so arbitration picks another one. The first launch
	// keeps its behaviour (the saturated choice is reported with its reason).
	kept := board.models[:0]
	for _, m := range board.models {
		qa, ok := board.accounts[m.Account]
		if ok && qa.IsSaturatedFor(domain.ScopesForModel(m.Tool, m.ID, m.Account)) {
			continue
		}
		kept = append(kept, m)
	}
	board.models = kept
	return board, nil
}

// loadArbitrationBoardWithAccounts is loadArbitrationBoard with a preloaded account
// list (a retry chain passes the accounts left after its tried exclusions, #1007).
func (s *OrchestrationService) loadArbitrationBoardWithAccounts(ctx context.Context, ownerUserID int64, installations []domain.Installation, preloaded []domain.ToolAccount) (*arbitrationBoard, error) {
	b := &arbitrationBoard{now: s.clock.Now().UTC(), arb: domain.NewDefaultArbiter()}
	accounts := preloaded
	if accounts == nil {
		var err error
		accounts, err = s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
		if err != nil {
			return nil, err
		}
	}
	b.toolAccounts = accounts
	quotas, err := s.repo.ListQuotasByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	if ovs, ovErr := s.repo.ListUserLevelOverrides(ctx, ownerUserID); ovErr == nil {
		b.overrides = ovs
	}
	if chs, chErr := s.repo.ListUserLevelModelChoices(ctx, ownerUserID); chErr == nil {
		b.choices = chs
	}

	quotasByAcc := make(map[int64][]domain.QuotaWindow)
	for _, q := range quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}
	b.accounts = make(map[string]domain.QuotaAccount, len(accounts))
	b.quotasByProv = make(map[string][]domain.QuotaWindow)
	for _, acc := range accounts {
		if acc.ManualOnly {
			b.arb.ManualOnly[acc.Provider] = true
		}
		b.quotasByProv[acc.Provider] = append(b.quotasByProv[acc.Provider], quotasByAcc[acc.ID]...)
	}
	for prov, wins := range b.quotasByProv {
		b.accounts[prov] = buildQuotaAccount(prov, wins, b.now)
	}
	b.arb.Suspended = domain.SuspendedProviders(accounts)
	b.arb.Unknown = domain.UnknownFillings(accounts, quotas, b.now)
	b.arb.Weights = domain.LaunchWeights(accounts)
	b.arb.PreferredTools = domain.PreferredToolsOf(accounts)
	b.arb.LastLaunch = s.lastLaunchByProvider(ctx, ownerUserID)
	b.arb.AccountTiers = domain.BillingTiersOf(accounts)
	b.arb.QuotaPaused = domain.QuotaPausedProviders(accounts, b.now)
	var activeByAccount map[int64]int
	hasLocal := false
	for _, acc := range accounts {
		if domain.EffectiveAccountBillingTier(acc) == domain.BillingTierLocal {
			hasLocal = true
			break
		}
	}
	if hasLocal {
		if openSessions, sessErr := s.repo.ListOpenSessionsForArbitration(ctx, ownerUserID); sessErr == nil {
			activeByAccount = domain.CountActiveSessionsByAccount(openSessions)
		}
	}
	b.arb.LocalUnavailable = domain.LocalUnavailableOf(installations, accounts, activeByAccount)
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	// The known installations go in unfiltered: filtering suspended ones here
	// first would leave an empty list that no longer says whether any
	// installation was known at all (#732).
	b.models = resolveArbitrableModelsForAccounts(installations, accounts, b.choices, b.overrides)
	return b, nil
}
