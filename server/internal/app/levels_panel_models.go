package app

import (
	"strings"

	"agora/server/internal/domain"
)

// LevelsPanelModel is a model the owner's machines offer, and the level it serves.
type LevelsPanelModel struct {
	Provider string
	Tool     string
	// Model is the identifier the owner's level settings use.
	Model  string
	Effort string
	// Rank is the level it serves now and DefaultRank the one of the grid; 0: it only runs
	// when named.
	Rank        int
	DefaultRank int
	// Current: at its level, the one its subscription gives now.
	Current bool
}

// panelModels lists the models of the grid these installations offer, then those they
// declare besides. Whatever keeps a subscription out of the automatic choice is left
// aside: the list says what each subscription gives when it is picked.
func (b *arbitrationBoard) panelModels(installations []domain.Installation) []LevelsPanelModel {
	same := func(id string) string { return strings.ReplaceAll(domain.BareModelID(id), ".", "-") }
	key := func(tool, id, settingsID string) string {
		return strings.ToLower(domain.NormalizeToolAlias(tool)) + "|" + same(id) + "|" + strings.ToLower(settingsID)
	}

	// The model each subscription gives at each level.
	offered := resolveArbitrableModelsWithOverrides(installations, false, b.overrides)
	byProvider := make(map[string][]domain.AvailableModel)
	for _, m := range offered {
		byProvider[m.Account] = append(byProvider[m.Account], m)
	}
	arb := b.arb.ToolNamed()
	arb.Suspended = nil
	current := make(map[string]bool)
	for _, models := range byProvider {
		for _, rank := range domain.AllLevelRanks {
			c := arb.Choose(models, b.accounts, rank, nil)
			if c != nil && domain.LevelOfRank(c.Model.Rank) == rank {
				current[key(c.Model.Tool, c.Model.ID, c.Model.SettingsID)] = true
			}
		}
	}

	var out []LevelsPanelModel
	seen := make(map[string]bool) // what the list holds, by the identifier a machine declares
	ids := make(map[string]bool)
	add := func(m domain.AvailableModel, resolvedID, levelID string) {
		k := key(m.Tool, resolvedID, m.SettingsID)
		if seen[k] {
			return
		}
		seen[k] = true
		ids[key(m.Tool, resolvedID, "")] = true
		rank := m.Rank
		if ov, ok := domain.LookupUserLevelOverride(b.overrides, m.Tool, levelID); ok {
			rank = ov.Rank
		}
		out = append(out, LevelsPanelModel{
			Provider: m.Account, Tool: m.Tool, Model: levelID, Effort: m.Effort,
			Rank: domain.LevelOfRank(rank), DefaultRank: domain.LevelOfRank(m.Rank), Current: rank > 0 && current[k],
		})
	}

	// The resolved models are those of the grid, in its order, less those no machine
	// offers; the identifier of the settings is the grid's.
	resolved := resolveArbitrableModels(installations, false)
	for _, m := range domain.ModelsFor(installations) {
		if len(resolved) == 0 {
			break
		}
		r := resolved[0]
		if r.Tool == m.Tool && r.SettingsID == m.SettingsID && r.Rank == m.Rank && strings.HasPrefix(same(r.ID), same(m.ID)) {
			add(m, r.ID, m.LevelID())
			resolved = resolved[1:]
		}
	}
	for _, inst := range installations {
		tool := domain.NormalizeToolAlias(inst.Tool)
		prov := domain.InstallationProvider(inst, b.toolAccounts)
		if prov == "" {
			continue
		}
		for _, id := range extractDeclaredModelIDs(inst.Capabilities) {
			if domain.IsToolOwnPick(id) || ids[key(tool, id, "")] {
				continue
			}
			add(domain.AvailableModel{Tool: tool, Account: prov}, id, id)
		}
	}
	return out
}
