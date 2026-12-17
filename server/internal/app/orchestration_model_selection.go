package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// GetUIModelSelection builds the arbitration preview for GET /api/v3/ui/model-selection.
func (s *OrchestrationService) GetUIModelSelection(ctx context.Context, actor domain.Actor) (ModelSelectionView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return ModelSelectionView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Model selection overview is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	quotas, err := s.repo.ListQuotasByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	installations, err := s.repo.ListInstallationsByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	autoSwitch, err := s.repo.GetUserAutoSwitchOnUnavailable(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	activeByProv, idleByProv := s.modelSelectionSessionCounts(ctx, actor.UserID, installations, accounts, now)
	accViews, quotaAccounts, arb := buildModelSelectionAccountViews(accounts, quotas, installations, activeByProv, idleByProv, now)
	arb.LastLaunch = s.lastLaunchByProvider(ctx, actor.UserID)
	var legacy []domain.UserLevelOverride
	if ovs, ovErr := s.repo.ListUserLevelOverrides(ctx, actor.UserID); ovErr == nil {
		legacy = ovs
	}
	var choices []domain.LevelModelChoice
	if chs, chErr := s.repo.ListUserLevelModelChoices(ctx, actor.UserID); chErr == nil {
		choices = chs
	}
	catalog := domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	inCatalog := declaredModelCatalogFunc(installations)
	levels := buildModelSelectionLevels(arb, catalog, choices, legacy, quotaAccounts, accounts, inCatalog)
	return ModelSelectionView{
		AutoSwitchOnUnavailable: autoSwitch,
		Accounts:                accViews,
		Levels:                  levels,
		Choices:                 choices,
		EvaluatedAt:             now,
	}, nil
}

// modelSelectionSessionCounts counts active and warm-idle sessions per provider.
func (s *OrchestrationService) modelSelectionSessionCounts(ctx context.Context, ownerUserID int64, installations []domain.Installation, accounts []domain.ToolAccount, now time.Time) (map[string]int, map[string]int) {
	activeByProv := make(map[string]int)
	idleByProv := make(map[string]int)
	openSessions, sessErr := s.repo.ListOpenSessionsForArbitration(ctx, ownerUserID)
	if sessErr != nil || len(openSessions) == 0 {
		return activeByProv, idleByProv
	}
	ids := make([]int64, 0, len(openSessions))
	for _, os := range openSessions {
		ids = append(ids, os.SessionID)
	}
	presences := s.GetSessionPresences(ctx, ids)
	for _, os := range openSessions {
		tool := inferSessionTool(os.Adapter, os.AgentType)
		prov := domain.ToolInstallationsProviderOnMachine(tool, os.MachineID, installations, accounts)
		if prov == "" {
			prov = domain.ProviderOfTool(tool)
		}
		if prov == "" {
			continue
		}
		p := presences[os.SessionID]
		inTurn := p.InTurn != nil && *p.InTurn
		startedAt := os.StartedAt
		cls := domain.ClassifyInFlightSession(inTurn, p.ActivityState, &startedAt, os.LastOwnMessageAt, now)
		switch cls {
		case "active":
			activeByProv[prov]++
		case "idle":
			idleByProv[prov]++
		}
	}
	return activeByProv, idleByProv
}

func buildModelSelectionAccountViews(accounts []domain.ToolAccount, quotas []domain.QuotaWindow, installations []domain.Installation, activeByProv, idleByProv map[string]int, now time.Time) ([]ToolAccountView, map[string]domain.QuotaAccount, domain.Arbiter) {
	quotasByAcc := make(map[int64][]domain.QuotaWindow)
	for _, q := range quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}
	instByAcc := make(map[int64][]domain.Installation)
	for _, inst := range installations {
		if inst.ToolAccountID != nil {
			instByAcc[*inst.ToolAccountID] = append(instByAcc[*inst.ToolAccountID], inst)
		}
	}
	quotaAccounts := make(map[string]domain.QuotaAccount, len(accounts))
	quotasByProv := make(map[string][]domain.QuotaWindow)
	arb := domain.NewDefaultArbiter()
	accViews := make([]ToolAccountView, 0, len(accounts))
	for _, acc := range accounts {
		if acc.ManualOnly {
			arb.ManualOnly[acc.Provider] = true
		}
		quotasByProv[acc.Provider] = append(quotasByProv[acc.Provider], quotasByAcc[acc.ID]...)
		qa := buildQuotaAccount(acc.Provider, quotasByAcc[acc.ID], now)
		scopesView := make(map[string]ScopeFillingView, len(qa.Scopes))
		for sc, sub := range qa.Scopes {
			scopesView[sc] = ScopeFillingView{Filling: shownFilling(sub.Filling()), Saturated: sub.IsSaturated()}
		}
		thresh5h := domain.PreventiveThreshold5h(acc.Provider, activeByProv[acc.Provider], idleByProv[acc.Provider], domain.PreventiveThreshold5hBase, domain.PreventiveThreshold5hFloor)
		state, _ := domain.EvaluateAccountState(quotasByAcc[acc.ID], now, domain.PreventiveThreshold, thresh5h, domain.WallThreshold, nil)
		accViews = append(accViews, ToolAccountView{
			Account:        acc,
			Quotas:         quotasByAcc[acc.ID],
			Installations:  instByAcc[acc.ID],
			Filling:        shownFilling(qa.Filling()),
			Saturated:      qa.IsSaturated(),
			ActiveSessions: activeByProv[acc.Provider],
			IdleSessions:   idleByProv[acc.Provider],
			Scopes:         scopesView,
			State:          state,
		})
	}
	arb.Suspended = domain.SuspendedProviders(accounts)
	arb.Unknown = domain.UnknownFillings(accounts, quotas, now)
	arb.Weights = domain.LaunchWeights(accounts)
	arb.PreferredTools = domain.PreferredToolsOf(accounts)
	for prov, wins := range quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, wins, now)
	}
	return accViews, quotaAccounts, arb
}

// declaredModelCatalogFunc builds the declared catalog lookup from owner
// installations for out_of_catalog reason reporting, nil when none declares models.
func declaredModelCatalogFunc(installations []domain.Installation) func(tool, modelID string) bool {
	declaredByTool := declaredModelsByTool(installations)
	if len(declaredByTool) == 0 {
		return nil
	}
	return func(tool, modelID string) bool {
		tl := strings.ToLower(domain.NormalizeToolAlias(tool))
		declared := declaredByTool[tl]
		if len(declared) == 0 {
			return false
		}
		_, ok := matchDeclaredModel(declared, modelID)
		return ok
	}
}

func declaredModelsByTool(installations []domain.Installation) map[string]map[string]string {
	declaredByTool := make(map[string]map[string]string)
	for _, inst := range installations {
		tl := strings.ToLower(strings.TrimSpace(inst.Tool))
		if tl == "" {
			continue
		}
		declared := buildDeclaredModelMap(inst.Capabilities)
		if len(declared) == 0 {
			continue
		}
		for _, key := range []string{tl, strings.ToLower(domain.NormalizeToolAlias(inst.Tool))} {
			if key == "" {
				continue
			}
			if declaredByTool[key] == nil {
				declaredByTool[key] = make(map[string]string, len(declared))
			}
			for k, v := range declared {
				if _, exists := declaredByTool[key][k]; !exists {
					declaredByTool[key][k] = v
				}
			}
		}
	}
	return declaredByTool
}

func buildModelSelectionLevels(arb domain.Arbiter, catalog []domain.AvailableModel, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride, quotaAccounts map[string]domain.QuotaAccount, accounts []domain.ToolAccount, inCatalog func(tool, modelID string) bool) []ModelSelectionLevelView {
	effectiveCatalog := domain.ApplyLevelChoices(catalog, choices, legacy)
	ranks := domain.AllLevelRanks
	levels := make([]ModelSelectionLevelView, 0, len(ranks))
	// As a launch tied to no project would get, unless that gives nothing.
	anyProject, noProject := arb, arb.ForProject(domain.ProjectMarks{NoProject: true}, accounts)
	for _, r := range ranks {
		arb := noProject
		choice := arb.Choose(effectiveCatalog, quotaAccounts, r, nil)
		if choice == nil {
			arb = anyProject
			choice = arb.Choose(effectiveCatalog, quotaAccounts, r, nil)
		}
		fb := arb.Fallback(effectiveCatalog, quotaAccounts, r, nil)
		saturated := choice != nil && arb.IsSaturatedModel(choice.Model, quotaAccounts)
		explanation := ""
		if choice != nil {
			explanation = fmt.Sprintf("%s on %s", choice.Model.LevelID(), choice.Model.Account)
			if choice.Filling != nil {
				explanation += fmt.Sprintf(" (%.0f%% full)", *choice.Filling)
			}
			if saturated {
				explanation += " — saturated"
			}
		}
		slug := domain.LevelRoles[r]
		candidates := arb.EvaluateLevelCandidates(catalog, choices, legacy, quotaAccounts, r, choice, inCatalog)
		levels = append(levels, ModelSelectionLevelView{
			Rank:        r,
			Slug:        slug,
			Role:        slug,
			Choice:      choice,
			Fallback:    fb,
			Saturated:   saturated,
			Explanation: explanation,
			Candidates:  candidates,
		})
	}
	return levels
}

// ListUserLevelOverridesByOwners loads per-owner legacy level overrides in a
// single batch query through OrchestrationLevelRepository.
func (s *OrchestrationService) ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error) {
	if s == nil || s.repo == nil || len(ownerUserIDs) == 0 {
		return nil, nil
	}
	return s.repo.ListUserLevelOverridesByOwners(ctx, ownerUserIDs)
}

// ListUserLevelModelChoicesByOwners loads per-owner per-level model choices
// (#838) in a single batch query through OrchestrationLevelRepository.
func (s *OrchestrationService) ListUserLevelModelChoicesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.LevelModelChoice, error) {
	if s == nil || s.repo == nil || len(ownerUserIDs) == 0 {
		return nil, nil
	}
	return s.repo.ListUserLevelModelChoicesByOwners(ctx, ownerUserIDs)
}

// ListUIToolAccounts returns tool accounts with their quotas and installations for GET /api/v3/ui/tool-accounts.
func (s *OrchestrationService) ListUIToolAccounts(ctx context.Context, actor domain.Actor) ([]ToolAccountView, error) {
	view, err := s.GetUIModelSelection(ctx, actor)
	if err != nil {
		return nil, err
	}
	return view.Accounts, nil
}
