package app

import (
	"strings"

	"agora/server/internal/domain"
)

type declaredModelIndex struct {
	installedTools map[string]bool
	byTool         map[string]map[string]string
	byToolProv     map[string]map[string]string
}

func indexDeclaredModels(installations []domain.Installation, accounts []domain.ToolAccount) declaredModelIndex {
	accProvByID := make(map[int64]string, len(accounts))
	for _, a := range accounts {
		accProvByID[a.ID] = strings.ToLower(strings.TrimSpace(a.Provider))
	}
	idx := declaredModelIndex{
		installedTools: make(map[string]bool, len(installations)),
		byTool:         make(map[string]map[string]string, len(installations)),
		byToolProv:     make(map[string]map[string]string),
	}
	for _, inst := range installations {
		idx.addInstallation(inst, accProvByID)
	}
	return idx
}

func (idx *declaredModelIndex) addInstallation(inst domain.Installation, accProvByID map[int64]string) {
	tl := strings.ToLower(strings.TrimSpace(inst.Tool))
	if tl == "" {
		return
	}
	idx.installedTools[tl] = true
	norm := strings.ToLower(domain.NormalizeToolAlias(inst.Tool))
	if norm != "" {
		idx.installedTools[norm] = true
	}
	if capIDs := extractDeclaredModelIDs(inst.Capabilities); len(capIDs) > 0 {
		addDeclaredIDsForTool(idx.byTool, tl, norm, capIDs)
	}
	for _, ia := range inst.Accounts {
		iaIDs := extractDeclaredModelIDsFromArray(ia.Models)
		if len(iaIDs) == 0 {
			continue
		}
		addDeclaredIDsForTool(idx.byTool, tl, norm, iaIDs)
		if prov := accProvByID[ia.ToolAccountID]; prov != "" {
			addDeclaredIDsForToolProv(idx.byToolProv, tl, norm, prov, iaIDs)
		}
	}
}

func addDeclaredIDsForTool(dst map[string]map[string]string, tl, norm string, ids []string) {
	addDeclaredIDs(dst, tl, ids)
	if norm != "" && norm != tl {
		addDeclaredIDs(dst, norm, ids)
	}
}

func addDeclaredIDsForToolProv(dst map[string]map[string]string, tl, norm, prov string, ids []string) {
	addDeclaredIDs(dst, tl+"|"+prov, ids)
	if norm != "" && norm != tl {
		addDeclaredIDs(dst, norm+"|"+prov, ids)
	}
}

func addDeclaredIDs(dst map[string]map[string]string, key string, ids []string) {
	if len(ids) == 0 {
		return
	}
	if dst[key] == nil {
		dst[key] = make(map[string]string, len(ids))
	}
	for _, id := range ids {
		low := strings.ToLower(id)
		if _, exists := dst[key][low]; !exists {
			dst[key][low] = id
		}
		if bare := domain.BareModelID(id); bare != "" && bare != low {
			if _, exists := dst[key][bare]; !exists {
				dst[key][bare] = id
			}
		}
		// The canonical family name keys a `:free` declared id by the bare
		// grid name that ranks it (e.g. grid "glm-5.3" for the declared
		// "kilo/z-ai/glm-5.3:free"): CanonicalModelID drops the variant
		// suffix the grid line cannot carry.
		if canon := domain.CanonicalModelID(id); canon != "" && canon != low && canon != domain.BareModelID(id) {
			if _, exists := dst[key][canon]; !exists {
				dst[key][canon] = id
			}
		}
	}
}

// resolveLocal: resolution for a LOCAL account — only the models that
// account's own provider declares on the installation (byToolProv), never
// the byTool fallback shared with the other accounts of the tool: a model
// another account declared (even with the same bare name) is not the local
// account's. Whatever the prefix counts: on a local subscription the
// model's prefix is the endpoint's id, not the provider's name.
func (idx declaredModelIndex) resolveLocal(toolLower, provLower, modelID string) (string, bool) {
	declared := idx.byToolProv[toolLower+"|"+provLower]
	if len(declared) == 0 {
		return "", false
	}
	return matchDeclaredModel(declared, modelID)
}

func (idx declaredModelIndex) resolve(toolLower, provLower, modelID string) (string, bool) {
	if provLower != "" {
		if declared := idx.byToolProv[toolLower+"|"+provLower]; len(declared) > 0 {
			return matchDeclaredModel(declared, modelID)
		}
	}
	declared := idx.byTool[toolLower]
	if len(declared) == 0 {
		// Once at least one installation on the machine declares a model catalog,
		// installations without a declared catalog must not be eligible for
		// speculative IDs of the grid that the host connector will reject.
		if len(idx.byTool) > 0 {
			return "", false
		}
		return modelID, true
	}
	return matchDeclaredModel(declared, modelID)
}

func localAccountProviders(accounts []domain.ToolAccount) map[string]bool {
	localProvs := map[string]bool{"local": true}
	for _, acc := range accounts {
		if domain.EffectiveAccountBillingTier(acc) != domain.BillingTierLocal {
			continue
		}
		if prov := strings.ToLower(strings.TrimSpace(acc.Provider)); prov != "" {
			localProvs[prov] = true
		}
	}
	return localProvs
}

func offerAllowedForAccounts(localProvs map[string]bool, provider, modelID string) bool {
	provLower := strings.ToLower(strings.TrimSpace(provider))
	if localProvs[provLower] {
		// A local account serves what it declared, whatever the prefix: on a
		// local subscription the prefix is the endpoint's id, not the
		// provider's name — only the shape is checked here (any "x/y"), the
		// declaration itself is resolved by resolveLocal.
		return domain.OfferModelAllowed("local", modelID)
	}
	return domain.OfferModelAllowed(provider, modelID)
}

func resolveArbitrableModels(installations []domain.Installation) []domain.AvailableModel {
	return resolveArbitrableModelsWithChoices(installations, nil, nil)
}

func resolveArbitrableModelsWithChoices(installations []domain.Installation, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) []domain.AvailableModel {
	return resolveArbitrableModelsForAccounts(installations, nil, choices, legacy)
}

// resolveArbitrableModelsForAccounts resolves the models automatic selection
// may take from the known installations: installations of suspended providers
// are left out, and when every known installation is suspended there is no
// candidate at all. With no known installation the grid alone is offered, as
// before (#732).
func resolveArbitrableModelsForAccounts(installations []domain.Installation, accounts []domain.ToolAccount, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) []domain.AvailableModel {
	if domain.AllKnownInstallationsSuspended(installations, accounts) {
		return nil
	}
	usable := domain.WithoutSuspendedInstallations(installations, accounts)
	return resolveDeclaredModelsForAccounts(usable, accounts, choices, legacy)
}

// resolveDeclaredModelsForAccounts resolves the declared models of the given
// installations without applying any suspension: the levels panel lists what
// a suspended subscription gives too, so it reads installations through this.
func resolveDeclaredModelsForAccounts(installations []domain.Installation, accounts []domain.ToolAccount, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) []domain.AvailableModel {
	idx := indexDeclaredModels(installations, accounts)
	localProvs := localAccountProviders(accounts)
	catalog := domain.ApplyLevelChoices(domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts), choices, legacy)

	models := make([]domain.AvailableModel, 0, len(catalog))
	for _, m := range catalog {
		tl := strings.ToLower(m.Tool)
		if len(idx.installedTools) > 0 && !idx.installedTools[tl] {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(m.Account))
		resolvedID, ok := idx.resolve(tl, prov, m.ID)
		if localProvs[prov] {
			// A local account resolves only against its own declarations.
			resolvedID, ok = idx.resolveLocal(tl, prov, m.ID)
		}
		if !ok || !offerAllowedForAccounts(localProvs, m.Account, resolvedID) {
			continue
		}
		m.ID = resolvedID
		models = append(models, m)
	}
	if len(models) == 0 && len(idx.installedTools) == 0 && len(idx.byTool) == 0 {
		return fallbackAllowedModels(catalog, localProvs)
	}
	return models
}

func fallbackAllowedModels(catalog []domain.AvailableModel, localProvs map[string]bool) []domain.AvailableModel {
	models := make([]domain.AvailableModel, 0, len(catalog))
	for _, m := range catalog {
		if localProvs[strings.ToLower(strings.TrimSpace(m.Account))] {
			// No installation, no declaration: a local model is never offered
			// here — only a declaration by the local account itself admits one
			// (resolveLocal in the main path).
			continue
		}
		if offerAllowedForAccounts(localProvs, m.Account, m.ID) {
			models = append(models, m)
		}
	}
	return models
}
