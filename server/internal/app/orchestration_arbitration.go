package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// arbitrationBoard holds all that decides which model serves a level at one
// moment: a launch picks from it, and the levels panel shows it.
type arbitrationBoard struct {
	now          time.Time
	toolAccounts []domain.ToolAccount
	// choices are the owner's per-level model choices (#838); overrides the
	// legacy rank-0 rows still read from user_level_overrides.
	choices      []domain.LevelModelChoice
	overrides    []domain.UserLevelOverride
	quotasByProv map[string][]domain.QuotaWindow
	accounts     map[string]domain.QuotaAccount
	arb          domain.Arbiter
	// catalog is every model the grid ranks here, models those a launch may take.
	catalog []domain.AvailableModel
	models  []domain.AvailableModel
}

func (s *OrchestrationService) loadArbitrationBoard(ctx context.Context, ownerUserID int64, installations []domain.Installation, _ bool) (*arbitrationBoard, error) {
	b := &arbitrationBoard{now: s.clock.Now().UTC(), arb: domain.NewDefaultArbiter()}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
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

// lastLaunchByProvider reads the date of the last launch on each provider, for
// free subscriptions without a reading to take turns (#970). A repository
// without the read, or a failed one, keeps the order the turns would give with
// no launches recorded.
func (s *OrchestrationService) lastLaunchByProvider(ctx context.Context, ownerUserID int64) map[string]time.Time {
	reader, ok := s.repo.(interface {
		ListProviderLastLaunches(ctx context.Context, ownerUserID int64) ([]domain.ProviderLastLaunch, error)
	})
	if !ok {
		return nil
	}
	launches, err := reader.ListProviderLastLaunches(ctx, ownerUserID)
	if err != nil {
		return nil
	}
	return domain.LastLaunchByProvider(launches)
}

// pick returns the model that serves a level, and why: "best_quota",
// "fallback" (a model of another level) or "saturated_best_quota".
func (b *arbitrationBoard) pick(rank int) (*domain.ArbitrationChoice, string) {
	choice := b.arb.Choose(b.models, b.accounts, rank, nil)
	saturated := func(m domain.AvailableModel) bool {
		return b.accounts[m.Account].IsSaturatedFor(domain.ScopesForModel(m.Tool, m.ID, m.Account))
	}
	if choice != nil && !saturated(choice.Model) {
		return choice, "best_quota"
	}
	if fb := b.arb.Fallback(b.models, b.accounts, rank, nil); fb != nil && (choice == nil || !saturated(fb.Model)) {
		// A saturated model of another level would be no better than the saturated
		// one of the level asked for.
		fb.Unavailable = domain.LevelUnavailableReason(b.candidates(rank, nil))
		return fb, "fallback"
	}
	if choice != nil {
		return choice, "saturated_best_quota"
	}
	return nil, "best_quota"
}

// candidates evaluates every model of a level; choice is the one it gives, nil
// when none of them does.
func (b *arbitrationBoard) candidates(rank int, choice *domain.ArbitrationChoice) []domain.LevelCandidate {
	return b.arb.EvaluateLevelCandidates(
		b.catalog, b.choices, b.overrides, b.accounts, rank, choice,
		func(tool, modelID string) bool { return offersModel(b.models, tool, modelID) },
	)
}

func (s *OrchestrationService) arbitrateForRank(ctx context.Context, ownerUserID int64, rank int, installations []domain.Installation, project domain.ProjectMarks, kind string) (*domain.ArbitrationChoice, error) {
	board, err := s.loadArbitrationBoard(ctx, ownerUserID, installations, false)
	if err != nil {
		return nil, err
	}
	if project.ClientZDR || project.NoSupervised {
		usable := domain.WithoutSuspendedInstallations(installations, board.toolAccounts)
		usable = domain.InstallationsForProject(usable, board.toolAccounts, project)
		board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, project, project.ClientZDR)
	}
	board.arb = board.arb.ForProject(project, board.toolAccounts)
	selected, reason := board.pick(rank)
	s.recordArbitration(ctx, ownerUserID, rank, selected, reason, project.ClientZDR, kind)
	return selected, nil
}

// arbitrateForTool picks the model of a tool that was named without one: among the models of
// that tool the machine offers, at the level asked, by the usual rule (fallback stated). A max model is never taken unless max was asked.
func (s *OrchestrationService) arbitrateForTool(ctx context.Context, ownerUserID int64, rank int, toolInsts []domain.Installation, project domain.ProjectMarks, kind string) (*domain.ArbitrationChoice, error) {
	board, err := s.loadArbitrationBoard(ctx, ownerUserID, toolInsts, false)
	if err != nil {
		return nil, err
	}
	usable := domain.WithoutSuspendedInstallations(toolInsts, board.toolAccounts)
	usable = domain.InstallationsForProject(usable, board.toolAccounts, project)
	// The tool was named: whatever keeps its subscription out of the automatic choice no
	// longer counts.
	board.arb = board.arb.ForProject(project, board.toolAccounts).ToolNamed()
	board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, project, project.ClientZDR)
	if rank < domain.MaxRank {
		kept := board.models[:0:0]
		for _, m := range board.models {
			if domain.MaxGuardRank(m, rank) < domain.MaxRank {
				kept = append(kept, m)
			}
		}
		board.models = kept
	}
	selected, reason := board.pick(rank)
	s.recordArbitration(ctx, ownerUserID, rank, selected, reason, project.ClientZDR, kind)
	return selected, nil
}

func (s *OrchestrationService) recordArbitration(ctx context.Context, ownerUserID int64, rank int, selected *domain.ArbitrationChoice, reason string, zdrRequired bool, kind string) {
	if selected != nil && ownerUserID > 0 {
		auditKind := strings.TrimSpace(kind)
		if auditKind == "" {
			auditKind = "spawn"
		}
		snapBytes, _ := json.Marshal(map[string]any{
			"filling":      roundedFilling(selected.Filling),
			"pace":         roundedPace(selected.Pace),
			"provider":     selected.Model.Account,
			"rank":         rank,
			"chosen_rank":  selected.Model.Rank,
			"zdr_required": zdrRequired,
			"effort":       selected.Model.Effort,
		})
		_ = s.repo.RecordArbitrationDecision(ctx, domain.ArbitrationAuditEntry{
			OwnerUserID:     ownerUserID,
			Kind:            auditKind,
			RequestedLevel:  domain.LevelRoles[rank],
			ChosenTool:      selected.Model.Tool,
			ChosenModel:     selected.Model.ID,
			AccountProvider: selected.Model.Account,
			Reason:          reason,
			QuotaSnapshot:   snapBytes,
		})
	}
}

// offersModel reports whether models holds modelID for tool, whatever the
// effort suffix the machine declares it with.
func offersModel(models []domain.AvailableModel, tool, modelID string) bool {
	want := strings.ReplaceAll(domain.BareModelID(modelID), ".", "-")
	for _, m := range models {
		have := strings.ReplaceAll(domain.BareModelID(m.ID), ".", "-")
		if strings.EqualFold(m.Tool, tool) && (have == want || strings.HasPrefix(have, want+"-")) {
			return true
		}
	}
	return false
}

// levelFallbackOf reads the level fallback recorded in launch or handoff
// parameters, nil when there is none.
func levelFallbackOf(params map[string]any) *domain.LevelFallback {
	raw, ok := params["level_fallback"].(map[string]any)
	if !ok {
		return nil
	}
	f := &domain.LevelFallback{
		Requested: jsonString(raw, "requested"),
		Obtained:  jsonString(raw, "obtained"),
		Reason:    jsonString(raw, "reason"),
	}
	if f.Requested == "" {
		return nil
	}
	return f
}

// HandoffLevelFallback returns the level fallback of a handoff, nil when its
// successor gets the level asked for.
func HandoffLevelFallback(h domain.Handoff) *domain.LevelFallback {
	var params map[string]any
	if len(h.Parameters) == 0 || json.Unmarshal(h.Parameters, &params) != nil {
		return nil
	}
	return levelFallbackOf(params)
}

// extractDeclaredModelIDs parses declared model identifiers from an
// installation's JSON capabilities payload, supporting both
// {"models": [{"id": "..."}]} and {"models": ["..."]}.
func extractDeclaredModelIDs(rawCaps []byte) []string {
	if len(rawCaps) == 0 {
		return nil
	}
	var capDoc struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(rawCaps, &capDoc) != nil || len(capDoc.Models) == 0 {
		return nil
	}
	out := make([]string, 0, len(capDoc.Models))
	for _, raw := range capDoc.Models {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if id := strings.TrimSpace(s); id != "" {
				out = append(out, id)
			}
			continue
		}
		var obj struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			if id := strings.TrimSpace(obj.ID); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

// toolDeclaresModels reports whether one of the installations declares a model catalog.
func toolDeclaresModels(insts []domain.Installation) bool {
	for _, inst := range insts {
		if len(extractDeclaredModelIDs(inst.Capabilities)) > 0 {
			return true
		}
	}
	return false
}

// buildDeclaredModelMap indexes an installation's declared model IDs by
// lowercase full ID, BareModelID and canonical family name -> declared ID.
// The canonical key lets a bare grid name resolve a `:free` declared id
// (e.g. "glm-5.3" for "kilo/z-ai/glm-5.3:free"), as in arbitration_catalog.
func buildDeclaredModelMap(rawCaps []byte) map[string]string {
	ids := extractDeclaredModelIDs(rawCaps)
	if len(ids) == 0 {
		return nil
	}
	declared := make(map[string]string, len(ids))
	for _, id := range ids {
		low := strings.ToLower(id)
		if _, exists := declared[low]; !exists {
			declared[low] = id
		}
		if bare := domain.BareModelID(id); bare != "" && bare != low {
			if _, exists := declared[bare]; !exists {
				declared[bare] = id
			}
		}
		if canon := domain.CanonicalModelID(id); canon != "" && canon != low && canon != domain.BareModelID(id) {
			if _, exists := declared[canon]; !exists {
				declared[canon] = id
			}
		}
	}
	return declared
}

// matchDeclaredModel checks whether modelID is present in declared (built by
// buildDeclaredModelMap), checking exact match, BareModelID, and
// -medium/-high/-low suffix resolution.
func matchDeclaredModel(declared map[string]string, modelID string) (string, bool) {
	if len(declared) == 0 {
		return "", false
	}
	low := strings.ToLower(strings.TrimSpace(modelID))
	if low == "" {
		return "", false
	}
	if exact, ok := declared[low]; ok {
		return exact, true
	}
	bare := domain.BareModelID(modelID)
	if bare != "" && bare != low {
		if exact, ok := declared[bare]; ok {
			return exact, true
		}
	}
	for _, suffix := range []string{"-medium", "-high", "-low"} {
		if exact, ok := declared[low+suffix]; ok {
			return exact, true
		}
		if bare != "" && bare != low {
			if exact, ok := declared[bare+suffix]; ok {
				return exact, true
			}
		}
	}
	return "", false
}

func findInstallationByIDOrTool(installations []domain.Installation, targetInstID *int64, tool string) *domain.Installation {
	if targetInstID != nil {
		for i := range installations {
			if installations[i].ID == *targetInstID {
				return &installations[i]
			}
		}
	}
	if tool != "" {
		norm := domain.NormalizeToolAlias(tool)
		for i := range installations {
			if strings.EqualFold(installations[i].Tool, tool) ||
				(norm != "" && strings.EqualFold(domain.NormalizeToolAlias(installations[i].Tool), norm)) {
				return &installations[i]
			}
		}
	}
	return nil
}

func extractDeclaredModelIDsFromArray(rawArray []byte) []string {
	return domain.ExtractDeclaredModelIDsFromArray(rawArray)
}

// buildQuotaAccount gathers the quota windows of a provider by scope, leaving out those
// reset since they were read.
func buildQuotaAccount(provider string, windows []domain.QuotaWindow, now time.Time) domain.QuotaAccount {
	byAcc := make(map[int64][]domain.QuotaWindow)
	var accOrder []int64
	for _, w := range windows {
		if w.ToolAccountID <= 0 {
			continue
		}
		if _, seen := byAcc[w.ToolAccountID]; !seen {
			accOrder = append(accOrder, w.ToolAccountID)
		}
		byAcc[w.ToolAccountID] = append(byAcc[w.ToolAccountID], w)
	}
	if len(accOrder) > 1 {
		var best domain.QuotaAccount
		bestFill := 0.0
		bestKnown := false
		for i, id := range accOrder {
			qa := buildSingleQuotaAccount(provider, byAcc[id], now)
			fill, known := qa.FillingFor(nil)
			if i == 0 || (known && (!bestKnown || fill < bestFill)) {
				best, bestFill, bestKnown = qa, fill, known
			}
		}
		return best
	}
	return buildSingleQuotaAccount(provider, windows, now)
}

func buildSingleQuotaAccount(provider string, windows []domain.QuotaWindow, now time.Time) domain.QuotaAccount {
	scopes := make(map[string]domain.QuotaAccount)
	for _, w := range windows {
		name := strings.ToLower(strings.TrimSpace(w.Scope))
		scope, ok := scopes[name]
		if !ok {
			scope = domain.QuotaAccount{
				Provider: provider,
				Quotas:   make(map[string]float64),
				Resets:   make(map[string]*time.Time),
				Now:      now,
			}
			scopes[name] = scope
		}
		if !domain.WindowEnabled(w, now) {
			continue
		}
		scope.Quotas[w.WindowName] = *w.Utilization
		scope.Resets[w.WindowName] = w.ResetsAt
	}
	return domain.QuotaAccount{Provider: provider, Now: now, Scopes: scopes}
}

// shownFilling is a filling as the interface shows it, nil without a reading.
func shownFilling(filling float64, known bool) *float64 {
	if !known {
		return nil
	}
	return roundedFilling(&filling)
}

func roundedFilling(filling *float64) *float64 {
	if filling == nil {
		return nil
	}
	rounded := round1(*filling)
	return &rounded
}

// shownPace is a pace as the interface shows it, nil without a reading.
func shownPace(pace float64, known bool) *float64 {
	if !known {
		return nil
	}
	return roundedPace(&pace)
}

func roundedPace(pace *float64) *float64 {
	if pace == nil {
		return nil
	}
	rounded := round2(*pace)
	return &rounded
}

func isValidCompatStatus(s string) bool {
	switch s {
	case domain.CompatStatusSupported, domain.CompatStatusUntestedNewer, domain.CompatStatusUnsupportedOlder, domain.CompatStatusUnknown:
		return true
	default:
		return false
	}
}

func (s *OrchestrationService) launchArbitrateUnsetToolModel(ctx context.Context, in LaunchSessionInput, rc launchRefusalContext, machineName string, ownerUserID int64, project domain.ProjectMarks, snap launchMachineSnapshot, usableInstallations []domain.Installation, rank int, sel launchSelection) (int, launchSelection, error) {
	if rank == 0 && sel.tool == "" && sel.model == "" {
		rank = domain.StandardRank
	}
	if len(snap.declared) > 0 && len(snap.available) == 0 {
		ref := domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("No confirmed spawnable tools are available on machine %q.", machineName),
			fmt.Sprintf("Confirm at least one installed tool on %s in the Machines view.", machineName),
			apiv3.FieldProblem{Name: "tool", Problem: "no confirmed tool available on target machine"},
		)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return rank, sel, ref
	}
	// An explicit effort wins over the one the arbitrated model asks for.
	sel.effort = strings.TrimSpace(in.Reasoning)
	if sel.effort != "" {
		sel.levelReason = "effort " + sel.effort + " was asked"
	}
	if sel.tool == "" && len(snap.unsuspended) > 0 && len(usableInstallations) == 0 {
		ref := domain.NoToolForProject(project, machineName)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return rank, sel, ref
	}
	if sel.tool == "" && sel.model == "" && rank > 0 && len(snap.available) > 0 {
		var choice *domain.ArbitrationChoice
		var err error
		if project.ClientZDR {
			choice, err = s.pickForClient(ctx, clientPick{
				OwnerUserID: ownerUserID, Rank: rank, Installations: usableInstallations, Kind: "spawn", Project: project,
			})
		} else {
			choice, err = s.arbitrateForRank(ctx, ownerUserID, rank, usableInstallations, project, "spawn")
		}
		if ref := asRefusal(err); ref != nil {
			s.notifyLaunchRefusal(ctx, rc, sel, ref)
			return rank, sel, ref
		}
		if err != nil {
			return rank, sel, err
		}
		if choice != nil {
			sel.tool = choice.Model.Tool
			sel.model = choice.Model.ID
			sel.provider = strings.ToLower(strings.TrimSpace(choice.Model.Account))
			if sel.effort == "" {
				sel.effort = choice.Model.Effort
			}
			if choice.Unavailable != "" {
				sel.levelReason = choice.Unavailable
			}
		}
	}
	return rank, sel, nil
}

func (s *OrchestrationService) launchPickModelForChosenTool(ctx context.Context, rc launchRefusalContext, ownerUserID int64, project domain.ProjectMarks, snap launchMachineSnapshot, usableInstallations []domain.Installation, rank int, sel launchSelection) (launchSelection, error) {
	if !project.ClientZDR && domain.IsToolOwnPick(sel.model) {
		// "auto" and "default" leave the pick to the tool: Odea picks instead (a client
		// project refuses them below, as it always did).
		sel.model = ""
	}
	if sel.model == "" && domain.NeedsZDRModel(project, sel.tool, sel.model, snap.available, snap.ownerAccounts) {
		return s.launchPickZDRModel(ctx, rc, ownerUserID, project, snap, rank, sel)
	}
	if sel.model == "" {
		if toolInsts := installationsOfTool(usableInstallations, sel.tool); toolDeclaresModels(toolInsts) {
			return s.launchPickDeclaredToolModel(ctx, ownerUserID, project, toolInsts, rank, sel)
		}
	}
	return sel, nil
}

func (s *OrchestrationService) launchPickZDRModel(ctx context.Context, rc launchRefusalContext, ownerUserID int64, project domain.ProjectMarks, snap launchMachineSnapshot, rank int, sel launchSelection) (launchSelection, error) {
	pickRank := rank
	if pickRank == 0 {
		pickRank = domain.StandardRank
	}
	choice, err := s.pickForClient(ctx, clientPick{
		OwnerUserID: ownerUserID, Rank: pickRank, Installations: installationsOfTool(snap.available, sel.tool),
		Kind: "spawn", Project: project, ToolNamed: true,
	})
	if ref := asRefusal(err); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return sel, ref
	}
	if err != nil {
		return sel, err
	}
	sel.model = choice.Model.ID
	if p := strings.ToLower(strings.TrimSpace(choice.Model.Account)); p != "" {
		sel.provider = p
	}
	if choice.Unavailable != "" {
		sel.levelReason = choice.Unavailable
	}
	return sel, nil
}

func (s *OrchestrationService) launchPickDeclaredToolModel(ctx context.Context, ownerUserID int64, project domain.ProjectMarks, toolInsts []domain.Installation, rank int, sel launchSelection) (launchSelection, error) {
	// A tool named without a model never runs on its own default, which may be a max
	// model: Odea picks among the models of that tool, at the level asked or standard.
	pickRank := rank
	if pickRank == 0 {
		pickRank = domain.StandardRank
	}
	choice, err := s.arbitrateForTool(ctx, ownerUserID, pickRank, toolInsts, project, "spawn")
	if err != nil {
		return sel, err
	}
	// No model Odea may pick (none, or only a max one nobody asked for): the tool keeps
	// its own choice, and the max-tier guardrail below judges it as before.
	if choice != nil && (domain.MaxGuardRank(choice.Model, pickRank) < domain.MaxRank || pickRank >= domain.MaxRank) {
		sel.model = choice.Model.ID
		if p := strings.ToLower(strings.TrimSpace(choice.Model.Account)); p != "" {
			sel.provider = p
		}
		if sel.effort == "" {
			sel.effort = choice.Model.Effort
		}
		if choice.Unavailable != "" {
			sel.levelReason = choice.Unavailable
		}
	}
	return sel, nil
}
