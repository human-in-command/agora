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
	// Rank is the level it serves now (the highest one a per-level choice names
	// it for, else its grid level) and DefaultRank the one of the grid; 0: it
	// only runs when named.
	Rank        int
	DefaultRank int
	UpToRank    int
	// ServesRanks are the levels it serves under the owner's choices (#838).
	ServesRanks []int
	// Current: at its level, the one its subscription gives now.
	Current bool
}

// panelModels lists the models of the grid these installations offer, then those they
// declare besides. Whatever keeps a subscription out of the automatic choice is left
// aside: the list says what each subscription gives when it is picked, suspended
// subscriptions included, so it resolves the declared models without filtering them.
func (b *arbitrationBoard) panelModels(installations []domain.Installation) []LevelsPanelModel {
	same := func(id string) string { return strings.ReplaceAll(domain.BareModelID(id), ".", "-") }
	key := func(tool, provider, id, settingsID string) string {
		return strings.ToLower(domain.NormalizeToolAlias(tool)) + "|" + strings.ToLower(strings.TrimSpace(provider)) + "|" + same(id) + "|" + strings.ToLower(settingsID)
	}

	// The model each subscription gives at each level.
	offered := resolveDeclaredModelsForAccounts(installations, b.toolAccounts, b.choices, b.overrides)
	byProvider := make(map[string][]domain.AvailableModel)
	servedByKey := make(map[string]domain.LevelsServed, len(offered))
	for _, m := range offered {
		byProvider[m.Account] = append(byProvider[m.Account], m)
		// The served set comes from the catalog entry of this very (tool,
		// provider) line, as ApplyLevelChoices computed it — never re-resolved
		// by bare name, which would leak another provider's line of the same
		// tool when two providers share a model name (#838).
		servedByKey[key(m.Tool, m.Account, m.ID, m.SettingsID)] = m.LevelsServed
	}
	arb := b.arb.ToolNamed()
	arb.Suspended = nil
	current := make(map[string]bool)
	for _, models := range byProvider {
		for _, rank := range domain.AllLevelRanks {
			c := arb.Choose(models, b.accounts, rank, nil)
			if c != nil && c.Model.ServesRank(rank) {
				current[key(c.Model.Tool, c.Model.Account, c.Model.ID, c.Model.SettingsID)] = true
			}
		}
	}

	var out []LevelsPanelModel
	seen := make(map[string]bool) // what the list holds, by the identifier a machine declares
	ids := make(map[string]bool)
	add := func(m domain.AvailableModel, resolvedID, levelID string) {
		k := key(m.Tool, m.Account, resolvedID, m.SettingsID)
		if seen[k] {
			return
		}
		seen[k] = true
		ids[key(m.Tool, m.Account, resolvedID, "")] = true
		served, ok := servedByKey[k]
		if !ok {
			// Declared outside the grid loop: it has no catalog line of its own
			// here, so its served set is the choices and legacy rank-0 rows on a
			// bare entry — never a loosely matched line of another tool or
			// provider, which would invent a range the model does not have.
			bare := []domain.AvailableModel{{ID: levelID, Tool: m.Tool, Account: m.Account, SettingsID: m.SettingsID}}
			served = domain.ApplyLevelChoices(bare, b.choices, b.overrides)[0].LevelsServed
		}
		servesRanks := domain.AvailableModel{ID: levelID, Tool: m.Tool, Account: m.Account, SettingsID: m.SettingsID, Rank: m.Rank, UpToRank: m.UpToRank, LevelsServed: served}.ServedLevels()
		rank := domain.LevelOfRank(m.Rank)
		entry := domain.AvailableModel{ID: levelID, Tool: m.Tool, Account: m.Account, SettingsID: m.SettingsID}
		if lvl := domain.HighestChosenLevel(b.choices, entry); lvl > 0 {
			rank = lvl
		}
		if len(servesRanks) == 0 {
			rank = 0 // serves nothing: it only runs when named
		}
		out = append(out, LevelsPanelModel{
			Provider: m.Account, Tool: m.Tool, Model: levelID, Effort: m.Effort,
			Rank: rank, DefaultRank: domain.LevelOfRank(m.Rank),
			UpToRank: domain.LevelOfRank(m.UpToRank), ServesRanks: servesRanks,
			Current: len(servesRanks) > 0 && current[k],
		})
	}

	// The resolved models are those of the grid, in its order, less those no machine
	// offers; the identifier of the settings is the grid's.
	resolved := resolveDeclaredModelsForAccounts(installations, b.toolAccounts, nil, nil)
	for _, m := range domain.ExpandLocalGridModels(domain.ModelsFor(installations), b.toolAccounts) {
		if len(resolved) == 0 {
			break
		}
		r := resolved[0]
		if r.Tool == m.Tool && r.Account == m.Account && r.SettingsID == m.SettingsID && r.Rank == m.Rank && strings.HasPrefix(same(r.ID), same(m.ID)) {
			add(m, r.ID, m.LevelID())
			resolved = resolved[1:]
		}
	}
	accProvByID := make(map[int64]string, len(b.toolAccounts))
	for _, acc := range b.toolAccounts {
		accProvByID[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	for _, inst := range installations {
		tool := domain.NormalizeToolAlias(inst.Tool)
		if len(inst.Accounts) > 0 {
			for _, ia := range inst.Accounts {
				prov := accProvByID[ia.ToolAccountID]
				if prov == "" {
					prov = domain.InstallationProvider(inst, b.toolAccounts)
				}
				if prov == "" {
					continue
				}
				for _, id := range extractDeclaredModelIDsFromArray(ia.Models) {
					if domain.IsToolOwnPick(id) || ids[key(tool, prov, id, "")] {
						continue
					}
					add(domain.AvailableModel{Tool: tool, Account: prov}, id, id)
				}
			}
			continue
		}
		prov := domain.InstallationProvider(inst, b.toolAccounts)
		if prov == "" {
			continue
		}
		for _, id := range extractDeclaredModelIDs(inst.Capabilities) {
			if domain.IsToolOwnPick(id) || ids[key(tool, prov, id, "")] {
				continue
			}
			add(domain.AvailableModel{Tool: tool, Account: prov}, id, id)
		}
	}
	return out
}
