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

// ResolveLaunchAccount derives the coherent tool_account_id for an installation
// and model from the installation's per-account model lists, never falling back
// to the tool's default account on a multi-account mismatch. When two or more
// accounts of the same provider offer the model, the one with more remaining
// margin wins.
func ResolveLaunchAccount(in LaunchAccountInput) LaunchAccountResult {
	inst := in.Installation
	accByID := make(map[int64]ToolAccount, len(in.Accounts))
	for _, a := range in.Accounts {
		accByID[a.ID] = a
	}
	suspendedProvs := SuspendedProviders(in.Accounts)
	isSuspended := func(acc ToolAccount) bool {
		return acc.Suspended || suspendedProvs[strings.ToLower(strings.TrimSpace(acc.Provider))]
	}
	quotasByAcc := make(map[int64][]QuotaWindow)
	for _, q := range in.Quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}

	modelID := strings.TrimSpace(in.ModelID)
	prefProv := strings.ToLower(strings.TrimSpace(in.PreferredProvider))

	selectFrom := func(candidates []accountCandidate) LaunchAccountResult {
		if len(candidates) == 0 {
			return LaunchAccountResult{}
		}
		var active, suspended []accountCandidate
		for _, c := range candidates {
			if isSuspended(c.acc) {
				suspended = append(suspended, c)
			} else {
				active = append(active, c)
			}
		}
		if len(active) == 0 {
			return LaunchAccountResult{
				Suspended: SuspendedRefusal(strings.ToLower(strings.TrimSpace(suspended[0].acc.Provider)), inst.Tool),
			}
		}
		if prefProv != "" && len(active) > 1 {
			var narrowed []accountCandidate
			for _, c := range active {
				if strings.EqualFold(strings.TrimSpace(c.acc.Provider), prefProv) {
					narrowed = append(narrowed, c)
				}
			}
			if len(narrowed) > 0 {
				active = narrowed
			}
		}
		best := pickBestAccountCandidate(active, inst.Tool, modelID, quotasByAcc, in.ActiveByAccount, in.Now)
		id := best.acc.ID
		return LaunchAccountResult{
			AccountID:       &id,
			Provider:        strings.ToLower(strings.TrimSpace(best.acc.Provider)),
			ResolvedModelID: best.resolvedModel,
		}
	}

	if modelID != "" && !IsToolOwnPick(modelID) {
		return resolveNamedModelAccount(inst, modelID, prefProv, in.Accounts, accByID, selectFrom)
	}
	return resolveDefaultModelAccount(inst, prefProv, in.Accounts, accByID, selectFrom)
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

func resolveNamedModelAccount(
	inst Installation,
	modelID, prefProv string,
	allAccounts []ToolAccount,
	accByID map[int64]ToolAccount,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if len(inst.Accounts) > 0 {
		var exactMatches, relaxedMatches, emptyModelIAs []accountCandidate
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
			if resolved, ok := matchModelIDExact(ids, modelID); ok {
				exactMatches = append(exactMatches, accountCandidate{acc: acc, ia: ia, resolvedModel: resolved})
			} else if trimmed := providerTrimmedModelID(acc.Provider, modelID); trimmed != "" {
				if resolved, ok := matchModelIDExact(ids, trimmed); ok {
					exactMatches = append(exactMatches, accountCandidate{acc: acc, ia: ia, resolvedModel: resolved})
				}
			} else if resolved, ok := matchModelIDInList(ids, modelID); ok {
				relaxedMatches = append(relaxedMatches, accountCandidate{acc: acc, ia: ia, resolvedModel: resolved})
			}
		}
		if len(exactMatches) > 0 {
			return selectFrom(exactMatches)
		}
		if len(relaxedMatches) > 0 {
			return selectFrom(relaxedMatches)
		}
		prefix := modelProviderPrefix(modelID)
		if len(emptyModelIAs) > 0 {
			if prefix != "" {
				var byPrefix []accountCandidate
				for _, c := range emptyModelIAs {
					if strings.EqualFold(strings.TrimSpace(c.acc.Provider), prefix) {
						byPrefix = append(byPrefix, c)
					}
				}
				if len(byPrefix) > 0 {
					return selectFrom(byPrefix)
				}
			} else {
				if prefProv != "" {
					var byPref []accountCandidate
					for _, c := range emptyModelIAs {
						if strings.EqualFold(strings.TrimSpace(c.acc.Provider), prefProv) {
							byPref = append(byPref, c)
						}
					}
					if len(byPref) > 0 {
						return selectFrom(byPref)
					}
				}
				if len(inst.Accounts) == 1 {
					return selectFrom(emptyModelIAs)
				}
			}
		}
		// Partially migrated installation: capabilities.models declares a
		// provider-prefixed model (e.g. requesty/... or kilo/...) whose account
		// exists for the owner even before installation_accounts lists it.
		if prefix != "" {
			if resolved, ok := matchModelIDInList(ExtractDeclaredModelIDs(inst.Capabilities), modelID); ok {
				var byOwnerProv []accountCandidate
				for _, a := range allAccounts {
					if strings.EqualFold(strings.TrimSpace(a.Provider), prefix) {
						byOwnerProv = append(byOwnerProv, accountCandidate{acc: a, resolvedModel: resolved})
					}
				}
				if len(byOwnerProv) > 0 {
					return selectFrom(byOwnerProv)
				}
			}
		}
		if InstallationDeclaresCatalog(inst) {
			return LaunchAccountResult{
				OutOfCatalog: ModelNotInToolCatalogRefusal(inst.MachineName, inst.Tool, modelID, InstallationAvailableModels(inst)),
			}
		}
		return LaunchAccountResult{}
	}

	// Legacy / unit-test installation without installation_accounts rows.
	targetProv := prefProv
	if targetProv == "" {
		if prefix := modelProviderPrefix(modelID); prefix != "" {
			for _, a := range allAccounts {
				if strings.EqualFold(strings.TrimSpace(a.Provider), prefix) {
					targetProv = prefix
					break
				}
			}
		}
	}
	if targetProv != "" {
		var byProv []accountCandidate
		for _, a := range allAccounts {
			if strings.EqualFold(strings.TrimSpace(a.Provider), targetProv) {
				byProv = append(byProv, accountCandidate{acc: a, resolvedModel: modelID})
			}
		}
		if len(byProv) > 0 {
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

func resolveDefaultModelAccount(
	inst Installation,
	prefProv string,
	allAccounts []ToolAccount,
	accByID map[int64]ToolAccount,
	selectFrom func([]accountCandidate) LaunchAccountResult,
) LaunchAccountResult {
	if len(inst.Accounts) > 0 {
		var bound []accountCandidate
		for i := range inst.Accounts {
			ia := &inst.Accounts[i]
			if acc, ok := accByID[ia.ToolAccountID]; ok {
				bound = append(bound, accountCandidate{acc: acc, ia: ia})
			}
		}
		if prefProv != "" {
			var byProv []accountCandidate
			for _, c := range bound {
				if strings.EqualFold(strings.TrimSpace(c.acc.Provider), prefProv) {
					byProv = append(byProv, c)
				}
			}
			if len(byProv) > 0 {
				return selectFrom(byProv)
			}
		}
		if len(bound) == 1 {
			return selectFrom(bound)
		}
		// Multiple bound accounts without a chosen model: only resolve if they
		// all belong to the same provider; never guess among distinct providers.
		if len(bound) > 1 {
			firstProv := strings.ToLower(strings.TrimSpace(bound[0].acc.Provider))
			sameProv := firstProv != ""
			for _, c := range bound[1:] {
				if !strings.EqualFold(strings.TrimSpace(c.acc.Provider), firstProv) {
					sameProv = false
					break
				}
			}
			if sameProv {
				return selectFrom(bound)
			}
		}
		return LaunchAccountResult{}
	}
	if prefProv != "" {
		var byProv []accountCandidate
		for _, a := range allAccounts {
			if strings.EqualFold(strings.TrimSpace(a.Provider), prefProv) {
				byProv = append(byProv, accountCandidate{acc: a})
			}
		}
		if len(byProv) > 0 {
			return selectFrom(byProv)
		}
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
	type scored struct {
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
	items := make([]scored, len(candidates))
	for i, c := range candidates {
		s := scored{cand: c, availSlots: -1, warmRank: 1}
		if EffectiveAccountBillingTier(c.acc) == BillingTierLocal && c.ia != nil {
			active := activeByAccount[c.acc.ID]
			s.activeCnt = active
			if ok, _ := LocalAccountHasCapacity(*c.ia, active); !ok {
				s.localBad = 1
			}
			if c.ia.AvailableSlots != nil {
				s.availSlots = *c.ia.AvailableSlots
			}
			if c.ia.Warm != nil && *c.ia.Warm {
				s.warmRank = 0
			}
		}
		if hasActiveQuotaBackoff(c.acc.Capabilities, now) {
			s.backoff = 1
		}
		qa := buildAccountQuotaView(c.acc.Provider, quotasByAcc[c.acc.ID], now)
		scopes := ScopesForModel(tool, modelID, c.acc.Provider)
		filling, hasFilling := qa.FillingFor(scopes)
		pace, _ := qa.PaceFor(scopes)
		switch {
		case !hasFilling:
			s.tier = tierUnread
		case filling >= SaturationThreshold:
			s.tier = tierFull
		case filling >= NearlyFull:
			s.tier = tierNearlyFull
		default:
			s.tier = tierRoom
		}
		s.filling = filling
		s.pace = pace
		items[i] = s
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.localBad != b.localBad {
			return a.localBad < b.localBad
		}
		if a.backoff != b.backoff {
			return a.backoff < b.backoff
		}
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.tier == tierRoom || a.tier == tierNearlyFull {
			if a.filling != b.filling {
				return a.filling < b.filling
			}
			if a.pace != b.pace {
				return a.pace > b.pace
			}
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
	})
	return items[0].cand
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
