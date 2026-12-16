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
	var overrides []domain.UserLevelOverride
	if ovs, ovErr := s.repo.ListUserLevelOverrides(ctx, actor.UserID); ovErr == nil {
		overrides = ovs
	}
	catalog := domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	effectiveCatalog := domain.ApplyUserLevelOverrides(catalog, overrides, true)
	inCatalog := declaredModelCatalogFunc(installations)
	levels := buildModelSelectionLevels(arb, catalog, effectiveCatalog, overrides, quotaAccounts, accounts, inCatalog)
	return ModelSelectionView{
		AutoSwitchOnUnavailable: autoSwitch,
		Accounts:                accViews,
		Levels:                  levels,
		Overrides:               overrides,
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

func buildModelSelectionLevels(arb domain.Arbiter, catalog, effectiveCatalog []domain.AvailableModel, overrides []domain.UserLevelOverride, quotaAccounts map[string]domain.QuotaAccount, accounts []domain.ToolAccount, inCatalog func(tool, modelID string) bool) []ModelSelectionLevelView {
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
		candidates := arb.EvaluateLevelCandidates(catalog, overrides, quotaAccounts, r, choice, inCatalog)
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

// ListUserLevelOverridesByOwners loads per-owner cognitive tier overrides in a
// single batch query through OrchestrationLevelRepository.
func (s *OrchestrationService) ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error) {
	if s == nil || s.repo == nil || len(ownerUserIDs) == 0 {
		return nil, nil
	}
	return s.repo.ListUserLevelOverridesByOwners(ctx, ownerUserIDs)
}

// SetUIModelSelectionLevels persists per-user cognitive tier overrides for
// PUT /api/v3/ui/model-selection/levels and returns the refreshed view.
func (s *OrchestrationService) SetUIModelSelectionLevels(ctx context.Context, actor domain.Actor, inputs []LevelOverrideInput) (ModelSelectionView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return ModelSelectionView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Model selection configuration is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	upserts, resets, err := parseLevelOverrideInputs(actor.UserID, inputs, now)
	if err != nil {
		return ModelSelectionView{}, err
	}
	if err := s.persistLevelOverrides(ctx, actor, upserts, resets, now); err != nil {
		return ModelSelectionView{}, err
	}
	return s.GetUIModelSelection(ctx, actor)
}

func parseLevelOverrideInputs(ownerUserID int64, inputs []LevelOverrideInput, now time.Time) ([]domain.UserLevelOverride, [][3]string, error) {
	var upserts []domain.UserLevelOverride
	var resets [][3]string
	for i, in := range inputs {
		tool := domain.NormalizeToolAlias(in.Tool)
		prov := strings.ToLower(strings.TrimSpace(in.Provider))
		modelID := strings.TrimSpace(in.ModelID)
		if tool == "" {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].tool is required.", i),
				"Specify a valid CLI tool name for each level override.",
				apiv3.FieldProblem{Name: "overrides", Problem: "tool is required"},
			)
		}
		if modelID == "" {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].model_id is required.", i),
				"Specify a valid model identifier for each level override.",
				apiv3.FieldProblem{Name: "overrides", Problem: "model_id is required"},
			)
		}
		if in.Rank == nil {
			resets = append(resets, [3]string{tool, prov, modelID})
			continue
		}
		if !domain.IsValidOverrideRank(*in.Rank) {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].rank (%d) must be 0 (disabled) or one of 10, 20, 30, 40, 50.", i, *in.Rank),
				"Use 0 to disable a model, or 10 (basic), 20 (standard), 30 (advanced), 40 (expert), 50 (max).",
				apiv3.FieldProblem{Name: "overrides", Problem: "invalid rank"},
			)
		}
		upserts = append(upserts, domain.UserLevelOverride{
			OwnerUserID: ownerUserID,
			Tool:        tool,
			Provider:    prov,
			ModelID:     modelID,
			Rank:        *in.Rank,
			UpdatedAt:   now,
		})
	}
	return upserts, resets, nil
}

func (s *OrchestrationService) persistLevelOverrides(ctx context.Context, actor domain.Actor, upserts []domain.UserLevelOverride, resets [][3]string, now time.Time) error {
	persist := func(txCtx context.Context) error {
		return s.persistLevelOverridesInTx(txCtx, actor, upserts, resets, now)
	}
	if s.tx != nil {
		return s.tx.WithinTx(ctx, persist)
	}
	return persist(ctx)
}

func (s *OrchestrationService) persistLevelOverridesInTx(txCtx context.Context, actor domain.Actor, upserts []domain.UserLevelOverride, resets [][3]string, now time.Time) error {
	stored, err := s.repo.ListUserLevelOverrides(txCtx, actor.UserID)
	if err != nil {
		return err
	}
	resetKeys := levelOverrideResetKeys(stored, resets)
	return s.repo.UpsertUserLevelOverrides(txCtx, actor.UserID, upserts, resetKeys, now)
}

func levelOverrideResetKeys(stored []domain.UserLevelOverride, resets [][3]string) [][3]string {
	resetKeys := append([][3]string(nil), resets...)
	seenReset := make(map[[3]string]bool, len(resetKeys))
	for _, key := range resetKeys {
		seenReset[key] = true
	}
	for _, reset := range resets {
		for _, ov := range stored {
			if domain.OverrideMatchesModelForProvider(ov, reset[0], reset[1], reset[2]) {
				key := [3]string{ov.Tool, ov.Provider, ov.ModelID}
				if !seenReset[key] {
					resetKeys = append(resetKeys, key)
					seenReset[key] = true
				}
			}
		}
	}
	return resetKeys
}

// ListUIToolAccounts returns tool accounts with their quotas and installations for GET /api/v3/ui/tool-accounts.
func (s *OrchestrationService) ListUIToolAccounts(ctx context.Context, actor domain.Actor) ([]ToolAccountView, error) {
	view, err := s.GetUIModelSelection(ctx, actor)
	if err != nil {
		return nil, err
	}
	return view.Accounts, nil
}
