package domain

import (
	"sort"
	"strings"
	"time"
)

// LaunchAccountInput holds the pure inputs for resolving which bound account
// of an installation serves a launch model.
type LaunchAccountInput struct {
	Installation      Installation
	ModelID           string
	PreferredProvider string
	Accounts          []ToolAccount
	Quotas            []QuotaWindow
	ActiveByAccount   map[int64]int
	Now               time.Time
}

// LaunchAccountResult is the outcome of resolving the account for a launch.
type LaunchAccountResult struct {
	AccountID       *int64
	Provider        string
	ResolvedModelID string
	Suspended       *Refusal
	OutOfCatalog    *Refusal
}

type accountCandidate struct {
	acc           ToolAccount
	ia            *InstallationAccount
	resolvedModel string
}

type scoredAccountCandidate struct {
	cand       accountCandidate
	localBad   int
	availSlots int
	activeCnt  int
	warmRank   int
	backoff    int
	tier       int
	filling    float64
	pace       float64
}

// ResolveLaunchAccount derives the coherent tool_account_id for an installation
// and model from the installation's per-account model lists, never falling back
// to the tool's default account on a multi-account mismatch. When two or more
// accounts of the same provider offer the model, the one with more remaining
// margin wins.
func ResolveLaunchAccount(in LaunchAccountInput) LaunchAccountResult {
	accByID := indexToolAccounts(in.Accounts)
	suspendedProvs := SuspendedProviders(in.Accounts)
	quotasByAcc := groupQuotasByAccount(in.Quotas)
	modelID := strings.TrimSpace(in.ModelID)
	prefProv := strings.ToLower(strings.TrimSpace(in.PreferredProvider))

	selectFrom := func(candidates []accountCandidate) LaunchAccountResult {
		return selectLaunchCandidate(candidates, in, modelID, prefProv, suspendedProvs, quotasByAcc)
	}
	if modelID != "" && !IsToolOwnPick(modelID) {
		return resolveNamedModelAccount(in.Installation, modelID, prefProv, in.Accounts, accByID, selectFrom)
	}
	return resolveDefaultModelAccount(in.Installation, prefProv, in.Accounts, accByID, selectFrom)
}

func indexToolAccounts(accounts []ToolAccount) map[int64]ToolAccount {
	out := make(map[int64]ToolAccount, len(accounts))
	for _, a := range accounts {
		out[a.ID] = a
	}
	return out
}

func groupQuotasByAccount(quotas []QuotaWindow) map[int64][]QuotaWindow {
	out := make(map[int64][]QuotaWindow)
	for _, q := range quotas {
		out[q.ToolAccountID] = append(out[q.ToolAccountID], q)
	}
	return out
}

func selectLaunchCandidate(
	candidates []accountCandidate,
	in LaunchAccountInput,
	modelID, prefProv string,
	suspendedProvs map[string]bool,
	quotasByAcc map[int64][]QuotaWindow,
) LaunchAccountResult {
	if len(candidates) == 0 {
		return LaunchAccountResult{}
	}
	active, suspended := partitionActiveCandidates(candidates, suspendedProvs)
	if len(active) == 0 {
		prov := strings.ToLower(strings.TrimSpace(suspended[0].acc.Provider))
		return LaunchAccountResult{Suspended: SuspendedRefusal(prov, in.Installation.Tool)}
	}
	active = narrowCandidatesByProvider(active, prefProv)
	best := pickBestAccountCandidate(active, in.Installation.Tool, modelID, quotasByAcc, in.ActiveByAccount, in.Now)
	id := best.acc.ID
	return LaunchAccountResult{
		AccountID:       &id,
		Provider:        strings.ToLower(strings.TrimSpace(best.acc.Provider)),
		ResolvedModelID: best.resolvedModel,
	}
}

func partitionActiveCandidates(
	candidates []accountCandidate,
	suspendedProvs map[string]bool,
) (active, suspended []accountCandidate) {
	for _, c := range candidates {
		prov := strings.ToLower(strings.TrimSpace(c.acc.Provider))
		if c.acc.Suspended || suspendedProvs[prov] {
			suspended = append(suspended, c)
		} else {
			active = append(active, c)
		}
	}
	return active, suspended
}

func narrowCandidatesByProvider(candidates []accountCandidate, provider string) []accountCandidate {
	if provider == "" || len(candidates) <= 1 {
		return candidates
	}
	var narrowed []accountCandidate
	for _, c := range candidates {
		if strings.EqualFold(strings.TrimSpace(c.acc.Provider), provider) {
			narrowed = append(narrowed, c)
		}
	}
	if len(narrowed) > 0 {
		return narrowed
	}
	return candidates
}

func filterCandidatesByProvider(candidates []accountCandidate, provider string) []accountCandidate {
	if provider == "" {
		return nil
	}
	var out []accountCandidate
	for _, c := range candidates {
		if strings.EqualFold(strings.TrimSpace(c.acc.Provider), provider) {
			out = append(out, c)
		}
	}
	return out
}

func filterAccountsByProvider(accounts []ToolAccount, provider, resolvedModel string) []accountCandidate {
	if provider == "" {
		return nil
	}
	var out []accountCandidate
	for _, a := range accounts {
		if strings.EqualFold(strings.TrimSpace(a.Provider), provider) {
			out = append(out, accountCandidate{acc: a, resolvedModel: resolvedModel})
		}
	}
	return out
}

func providerTrimmedModelID(provider, modelID string) string {
	prov := strings.ToLower(strings.TrimSpace(provider))
	raw := strings.TrimSpace(modelID)
	if prov == "" || raw == "" {
		return ""
	}
	prefix := prov + "/"
	if strings.HasPrefix(strings.ToLower(raw), prefix) {
		return strings.TrimSpace(raw[len(prefix):])
	}
	return ""
}

func matchBoundAccountModel(acc ToolAccount, ids []string, modelID string) (resolved string, exact, ok bool) {
	if r, matched := matchModelIDExact(ids, modelID); matched {
		return r, true, true
	}
	if trimmed := providerTrimmedModelID(acc.Provider, modelID); trimmed != "" {
		if r, matched := matchModelIDExact(ids, trimmed); matched {
			return r, true, true
		}
		return "", false, false
	}
	if r, matched := matchModelIDInList(ids, modelID); matched {
		return r, false, true
	}
	return "", false, false
}

func classifyBoundAccountMatches(
	inst Installation,
	modelID string,
	accByID map[int64]ToolAccount,
) (exactMatches, relaxedMatches, emptyModelIAs []accountCandidate) {
	for i := range inst.Accounts {
		ia := &inst.Accounts[i]
		acc, ok := accByID[ia.ToolAccountID]
		if !ok {
			continue
		}
		ids := ExtractDeclaredModelIDsFromArray(ia.Models)
		if len(ids) == 0 {
			emptyModelIAs = append(emptyModelIAs, accountCandidate{acc: acc, ia: ia, resolvedModel: modelID})
			continue
		}
		resolved, isExact, matched := matchBoundAccountModel(acc, ids, modelID)
		if !matched {
			continue
		}
		cand := accountCandidate{acc: acc, ia: ia, resolvedModel: resolved}
		if isExact {
			exactMatches = append(exactMatches, cand)
		} else {
			relaxedMatches = append(relaxedMatches, cand)
		}
	}
	return exactMatches, relaxedMatches, emptyModelIAs
}

func matchEmptyModelCandidates(
	emptyModelIAs []accountCandidate,
	inst Installation,
	prefix, prefProv string,
) []accountCandidate {
	if len(emptyModelIAs) == 0 {
		return nil
	}
	if prefix != "" {
		return filterCandidatesByProvider(emptyModelIAs, prefix)
	}
	if byPref := filterCandidatesByProvider(emptyModelIAs, prefProv); len(byPref) > 0 {
		return byPref
	}
	if len(inst.Accounts) == 1 {
		return emptyModelIAs
	}
	return nil
}

func matchCapabilitiesPrefixAccounts(
	inst Installation,
	modelID, prefix string,
	allAccounts []ToolAccount,
) []accountCandidate {
	if prefix == "" {
		return nil
	}
	resolved, ok := matchModelIDInList(ExtractDeclaredModelIDs(inst.Capabilities), modelID)
	if !ok {
		return nil
	}
	return filterAccountsByProvider(allAccounts, prefix, resolved)
}

func resolveNamedModelAccount(
	inst Installation,
	modelID, prefProv string,
	allAccounts []ToolAccount,
	accByID map[int64]ToolAccount,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if len(inst.Accounts) == 0 {
		return resolveNamedModelLegacy(inst, modelID, prefProv, allAccounts, accByID, selectFrom)
	}
	exactMatches, relaxedMatches, emptyModelIAs := classifyBoundAccountMatches(inst, modelID, accByID)
	if len(exactMatches) > 0 {
		return selectFrom(exactMatches)
	}
	if len(relaxedMatches) > 0 {
		return selectFrom(relaxedMatches)
	}
	prefix := modelProviderPrefix(modelID)
	if matched := matchEmptyModelCandidates(emptyModelIAs, inst, prefix, prefProv); len(matched) > 0 {
		return selectFrom(matched)
	}
	if matched := matchCapabilitiesPrefixAccounts(inst, modelID, prefix, allAccounts); len(matched) > 0 {
		return selectFrom(matched)
	}
	if InstallationDeclaresCatalog(inst) {
		// A model the tool offers, but that none of the owner's accounts serves, is not a
		// model missing from the catalog: say what is true.
		if _, offered := MatchInstallationModel(inst, modelID); offered {
			return LaunchAccountResult{OutOfCatalog: ModelNotServedByAccountRefusal(inst.MachineName, inst.Tool, modelID)}
		}
		return LaunchAccountResult{
			OutOfCatalog: ModelNotInToolCatalogRefusal(inst.MachineName, inst.Tool, modelID, InstallationAvailableModels(inst)),
		}
	}
	return LaunchAccountResult{}
}

func resolveLegacyTargetProvider(prefProv, modelID string, allAccounts []ToolAccount) string {
	if prefProv != "" {
		return prefProv
	}
	prefix := modelProviderPrefix(modelID)
	if prefix == "" {
		return ""
	}
	for _, a := range allAccounts {
		if strings.EqualFold(strings.TrimSpace(a.Provider), prefix) {
			return prefix
		}
	}
	return ""
}

func resolveNamedModelLegacy(
	inst Installation,
	modelID, prefProv string,
	allAccounts []ToolAccount,
	accByID map[int64]ToolAccount,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if targetProv := resolveLegacyTargetProvider(prefProv, modelID, allAccounts); targetProv != "" {
		if byProv := filterAccountsByProvider(allAccounts, targetProv, modelID); len(byProv) > 0 {
			return selectFrom(byProv)
		}
		return LaunchAccountResult{}
	}
	if !SupportsParallelAccounts(inst.Tool) && inst.ToolAccountID != nil {
		if acc, ok := accByID[*inst.ToolAccountID]; ok {
			return selectFrom([]accountCandidate{{acc: acc, resolvedModel: modelID}})
		}
	}
	return LaunchAccountResult{}
}

func boundAccountCandidates(inst Installation, accByID map[int64]ToolAccount) []accountCandidate {
	var bound []accountCandidate
	for i := range inst.Accounts {
		ia := &inst.Accounts[i]
		if acc, ok := accByID[ia.ToolAccountID]; ok {
			bound = append(bound, accountCandidate{acc: acc, ia: ia})
		}
	}
	return bound
}

func allCandidatesShareProvider(candidates []accountCandidate) bool {
	if len(candidates) == 0 {
		return false
	}
	firstProv := strings.ToLower(strings.TrimSpace(candidates[0].acc.Provider))
	if firstProv == "" {
		return false
	}
	for _, c := range candidates[1:] {
		if !strings.EqualFold(strings.TrimSpace(c.acc.Provider), firstProv) {
			return false
		}
	}
	return true
}

func resolveDefaultModelBound(
	bound []accountCandidate,
	prefProv string,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if byProv := filterCandidatesByProvider(bound, prefProv); len(byProv) > 0 {
		return selectFrom(byProv)
	}
	if len(bound) == 1 || (len(bound) > 1 && allCandidatesShareProvider(bound)) {
		return selectFrom(bound)
	}
	return LaunchAccountResult{}
}

func resolveDefaultModelAccount(
	inst Installation,
	prefProv string,
	allAccounts []ToolAccount,
	accByID map[int64]ToolAccount,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if len(inst.Accounts) > 0 {
		return resolveDefaultModelBound(boundAccountCandidates(inst, accByID), prefProv, selectFrom)
	}
	if byProv := filterAccountsByProvider(allAccounts, prefProv, ""); len(byProv) > 0 {
		return selectFrom(byProv)
	}
	if !SupportsParallelAccounts(inst.Tool) && inst.ToolAccountID != nil {
		if acc, ok := accByID[*inst.ToolAccountID]; ok {
			return selectFrom([]accountCandidate{{acc: acc}})
		}
	}
	return LaunchAccountResult{}
}

func pickBestAccountCandidate(
	candidates []accountCandidate,
	tool, modelID string,
	quotasByAcc map[int64][]QuotaWindow,
	activeByAccount map[int64]int,
	now time.Time,
) accountCandidate {
	if len(candidates) == 1 {
		return candidates[0]
	}
	items := make([]scoredAccountCandidate, len(candidates))
	for i, c := range candidates {
		items[i] = scoreAccountCandidate(c, tool, modelID, quotasByAcc, activeByAccount, now)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return compareScoredCandidates(items[i], items[j])
	})
	return items[0].cand
}

func scoreAccountCandidate(
	c accountCandidate,
	tool, modelID string,
	quotasByAcc map[int64][]QuotaWindow,
	activeByAccount map[int64]int,
	now time.Time,
) scoredAccountCandidate {
	s := scoredAccountCandidate{cand: c, availSlots: -1, warmRank: 1}
	applyLocalCandidateScore(&s, activeByAccount)
	if hasActiveQuotaBackoff(c.acc.Capabilities, now) {
		s.backoff = 1
	}
	qa := buildAccountQuotaView(c.acc.Provider, quotasByAcc[c.acc.ID], now)
	scopes := ScopesForModel(tool, modelID, c.acc.Provider)
	filling, hasFilling := qa.FillingFor(scopes)
	pace, _ := qa.PaceFor(scopes)
	s.tier = fillingTier(filling, hasFilling)
	s.filling = filling
	s.pace = pace
	return s
}

func applyLocalCandidateScore(s *scoredAccountCandidate, activeByAccount map[int64]int) {
	if EffectiveAccountBillingTier(s.cand.acc) != BillingTierLocal || s.cand.ia == nil {
		return
	}
	active := activeByAccount[s.cand.acc.ID]
	s.activeCnt = active
	if ok, _ := LocalAccountHasCapacity(*s.cand.ia, active); !ok {
		s.localBad = 1
	}
	if s.cand.ia.AvailableSlots != nil {
		s.availSlots = *s.cand.ia.AvailableSlots
	}
	if s.cand.ia.Warm != nil && *s.cand.ia.Warm {
		s.warmRank = 0
	}
}

func fillingTier(filling float64, hasFilling bool) int {
	switch {
	case !hasFilling:
		return tierUnread
	case filling >= SaturationThreshold:
		return tierFull
	case filling >= NearlyFull:
		return tierNearlyFull
	default:
		return tierRoom
	}
}

func compareScoredCandidates(a, b scoredAccountCandidate) bool {
	if a.localBad != b.localBad {
		return a.localBad < b.localBad
	}
	if a.backoff != b.backoff {
		return a.backoff < b.backoff
	}
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if (a.tier == tierRoom || a.tier == tierNearlyFull) && (a.filling != b.filling || a.pace != b.pace) {
		if a.filling != b.filling {
			return a.filling < b.filling
		}
		return a.pace > b.pace
	}
	if a.availSlots != b.availSlots {
		return a.availSlots > b.availSlots
	}
	if a.activeCnt != b.activeCnt {
		return a.activeCnt < b.activeCnt
	}
	if a.warmRank != b.warmRank {
		return a.warmRank < b.warmRank
	}
	return a.cand.acc.ID < b.cand.acc.ID
}

func buildAccountQuotaView(provider string, windows []QuotaWindow, now time.Time) QuotaAccount {
	scopes := make(map[string]QuotaAccount)
	for _, w := range windows {
		name := strings.ToLower(strings.TrimSpace(w.Scope))
		sc, ok := scopes[name]
		if !ok {
			sc = QuotaAccount{
				Provider: provider,
				Quotas:   make(map[string]float64),
				Resets:   make(map[string]*time.Time),
				Now:      now,
			}
			scopes[name] = sc
		}
		if !WindowEnabled(w, now) {
			continue
		}
		sc.Quotas[w.WindowName] = *w.Utilization
		sc.Resets[w.WindowName] = w.ResetsAt
	}
	return QuotaAccount{Provider: provider, Now: now, Scopes: scopes}
}
