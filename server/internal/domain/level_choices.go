package domain

import (
	"sort"
	"strings"
)

// Per-level model choices (#838): the owner picks, for each cognitive level of a
// (tool, provider), the one model that serves it — or none. One choice per level,
// never one rank per model: a chosen model keeps serving its catalog default
// levels, and an untouched level keeps exactly the default behavior.

// LevelsServed is the set of cognitive tier ranks (10..50) a model serves, as a
// bitmask (bit for rank r is 1 << (r - 10)). Small, comparable; ServesRank reads it.
// Bit 62 is the computed marker: a zero LevelsServed means "not computed yet"
// (ServesRank falls back to Rank/UpToRank); a set with only the marker means
// "computed, serves nothing". The marker never collides with a rank bit (ranks
// are 10..MaxRank, i.e. bits 0..40).
type LevelsServed uint64

const levelsComputed LevelsServed = 1 << 62

// MarkComputed flags the set as computed by ApplyLevelChoices.
func (s *LevelsServed) MarkComputed() { *s |= levelsComputed }

// Computed reports whether the set was computed (even if empty).
func (s LevelsServed) Computed() bool { return s&levelsComputed != 0 }

// Set adds rank to the set (ranks outside 10..MaxRank are ignored).
func (s *LevelsServed) Set(rank int) {
	if rank >= 10 && rank <= MaxRank {
		*s |= 1 << (rank - 10)
	}
}

// Clear removes rank from the set.
func (s *LevelsServed) Clear(rank int) {
	if rank >= 10 && rank <= MaxRank {
		*s &^= 1 << (rank - 10)
	}
}

// ranksOfLevel returns every rank that belongs to the canonical level L:
// L itself and its sub-level notch (LevelOfRank maps both to L).
func ranksOfLevel(level int) []int {
	var out []int
	for r := 10; r <= MaxRank; r++ {
		if LevelOfRank(r) == level {
			out = append(out, r)
		}
	}
	return out
}

// SetLevel adds every rank of the canonical level L to the set: a choice
// addresses a level, so it must cover the level's notch too, else the level
// still shows as served.
func (s *LevelsServed) SetLevel(level int) {
	for _, r := range ranksOfLevel(level) {
		s.Set(r)
	}
}

// ClearLevel removes every rank of the canonical level L from the set.
func (s *LevelsServed) ClearLevel(level int) {
	for _, r := range ranksOfLevel(level) {
		s.Clear(r)
	}
}

// Has reports whether rank is in the set.
func (s LevelsServed) Has(rank int) bool {
	return rank >= 10 && rank <= MaxRank && s&(1<<(rank-10)) != 0
}

// Ranks returns the sorted ranks in the set.
func (s LevelsServed) Ranks() []int {
	var out []int
	for r := 10; r <= MaxRank; r++ {
		if s.Has(r) {
			out = append(out, r)
		}
	}
	return out
}

// LevelsServedOf is the default served set of a catalog entry (rank, upToRank):
// its base level (sub-level notches included, as ServesRank always did) plus
// every rank strictly above it up to upToRank, which never reaches MaxRank.
func LevelsServedOf(rank, upToRank int) LevelsServed {
	if rank <= 0 {
		return 0
	}
	base := LevelOfRank(rank)
	if base <= 0 {
		return 0
	}
	var s LevelsServed
	s.Set(base)
	if upToRank > base && upToRank < MaxRank {
		for r := base + 1; r <= upToRank; r++ {
			s.Set(r)
		}
	}
	return s
}

// LevelModelChoice is one owner's choice for one level of one (tool, provider),
// as stored by user_level_model_choices (#838). ModelID "" means "no model at
// this level"; no choice at all means Odea's default. Provider "" is the wildcard
// for every provider of the tool; an exact provider wins over it.
type LevelModelChoice struct {
	Tool      string
	Provider  string
	LevelRank int
	// ModelID is the catalog identifier (LevelID, effort included) of the chosen
	// model; "" empties the level.
	ModelID string
}

// choiceMatchesModel reports whether a choice addresses the model: same tool,
// provider wildcard or exact, same model id (LevelID first, bare id as fallback).
func choiceMatchesModel(c LevelModelChoice, m AvailableModel) bool {
	cTool := strings.ToLower(NormalizeToolAlias(c.Tool))
	mTool := strings.ToLower(NormalizeToolAlias(m.Tool))
	if cTool == "" || mTool == "" || cTool != mTool {
		return false
	}
	cProv := strings.ToLower(strings.TrimSpace(c.Provider))
	mProv := strings.ToLower(strings.TrimSpace(m.Account))
	if cProv != "" && mProv != "" && cProv != mProv {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(c.ModelID), m.LevelID()) {
		return true
	}
	cBare, mBare := BareModelID(c.ModelID), BareModelID(m.LevelID())
	return cBare != "" && cBare == mBare
}

// levelChoicesFor returns the choices of one (tool, provider-account), per rank,
// split into exact-provider choices and wildcard (provider "") ones: an exact
// choice wins over the wildcard for that rank.
func levelChoicesFor(choices []LevelModelChoice, tool, provider string) (exact, wild map[int]string) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	exact = map[int]string{}
	wild = map[int]string{}
	for _, c := range choices {
		if !strings.EqualFold(strings.ToLower(NormalizeToolAlias(c.Tool)), strings.ToLower(NormalizeToolAlias(tool))) {
			continue
		}
		cProv := strings.ToLower(strings.TrimSpace(c.Provider))
		if c.LevelRank < 10 || c.LevelRank > MaxRank {
			continue
		}
		if cProv == prov && prov != "" {
			exact[c.LevelRank] = strings.TrimSpace(c.ModelID)
		} else if cProv == "" {
			wild[c.LevelRank] = strings.TrimSpace(c.ModelID)
		}
	}
	return exact, wild
}

// providerOffersModel reports whether the catalog has a model of this
// (tool, provider-account) with the given id (LevelID first, bare id fallback).
func providerOffersModel(models []AvailableModel, tool, provider, modelID string) bool {
	tool = strings.ToLower(NormalizeToolAlias(tool))
	provider = strings.ToLower(strings.TrimSpace(provider))
	for _, m := range models {
		if strings.ToLower(NormalizeToolAlias(m.Tool)) != tool {
			continue
		}
		if strings.ToLower(strings.TrimSpace(m.Account)) != provider {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(modelID), m.LevelID()) {
			return true
		}
		if b, mb := BareModelID(modelID), BareModelID(m.LevelID()); b != "" && b == mb {
			return true
		}
	}
	// The static grid counts too, scoped to this provider's own lines: a
	// named-model resolution runs on a one-entry catalog, but the grid still
	// knows whether this provider offers the named model.
	if entry, ok := gridLineForProvider(tool, provider, modelID, ""); ok &&
		strings.ToLower(strings.TrimSpace(entry.Account)) == provider {
		return true
	}
	return false
}

// applyLevelChoice applies one (tool, provider, level) choice to the model's
// served set: the chosen model is added, every other model of the level is
// removed, and "" ("no model") empties the level. The whole level band is
// set or cleared (canonical rank and its notch), never the rank bit alone.
func applyLevelChoice(served *LevelsServed, choices []LevelModelChoice, m AvailableModel, rank int, modelID string) {
	switch {
	case modelID == "":
		served.ClearLevel(rank)
	case choiceModelMatchesID(choices, m, rank, modelID):
		served.SetLevel(rank)
	default:
		served.ClearLevel(rank)
	}
}

// legacyDisabled reports whether a legacy user_level_overrides row of rank 0
// (never written again, but still read) disables the model.
func legacyDisabled(legacy []UserLevelOverride, m AvailableModel) bool {
	for i := range legacy {
		if legacy[i].Rank == 0 && overrideMatchesModelForProvider(legacy[i], m.Tool, m.Account, m.LevelID()) {
			return true
		}
	}
	return false
}

// choiceNamesModel reports whether any choice names the model (any level): such a
// choice lifts a legacy rank-0 disable.
func choiceNamesModel(choices []LevelModelChoice, m AvailableModel) bool {
	for _, c := range choices {
		if c.ModelID != "" && choiceMatchesModel(c, m) {
			return true
		}
	}
	return false
}

// ApplyLevelChoices applies the owner's per-level model choices to a catalog (#838).
// For each level of a (tool, provider) with a choice, only the chosen model serves
// it ("" empties the level); every other level keeps the catalog default exactly.
// A chosen model also serves its default levels. A legacy rank-0 override still
// removes its model, unless a choice names it. A chosen model missing from the
// catalog is appended as a candidate serving its chosen levels. The result carries
// each model's served set in LevelsServed, which ServesRank reads.
func ApplyLevelChoices(models []AvailableModel, choices []LevelModelChoice, legacy []UserLevelOverride) []AvailableModel {
	out := make([]AvailableModel, 0, len(models)+len(choices))
	matched := matchedChoices(models, choices)
	for _, m := range models {
		out = append(out, applyChoicesToModel(models, choices, legacy, m))
	}
	out = append(out, materializeUnmatchedChoices(choices, matched)...)
	return out
}

// matchedChoices marks the choices a catalog model answers; the unmatched chosen
// models are materialized by materializeUnmatchedChoices.
func matchedChoices(models []AvailableModel, choices []LevelModelChoice) []bool {
	matched := make([]bool, len(choices))
	for i, c := range choices {
		if c.ModelID == "" {
			continue
		}
		for _, m := range models {
			if choiceMatchesModel(c, m) {
				matched[i] = true
				break
			}
		}
	}
	return matched
}

// applyChoicesToModel applies one catalog model's choices and legacy rank-0 row
// to its served set. Rank keeps the catalog value: the max guardrail reads it.
func applyChoicesToModel(models []AvailableModel, choices []LevelModelChoice, legacy []UserLevelOverride, m AvailableModel) AvailableModel {
	if legacyDisabled(legacy, m) && !choiceNamesModel(choices, m) {
		// An old rank-0 row still removes the model, until a choice names it.
		m.LevelsServed = levelsComputed // computed, serves nothing
		return m
	}
	served := LevelsServedOf(m.Rank, m.UpToRank)
	exact, wild := levelChoicesFor(choices, m.Tool, m.Account)
	for rank, modelID := range exact {
		applyLevelChoice(&served, choices, m, rank, modelID)
	}
	for rank, modelID := range wild {
		// A wildcard choice naming a model applies only to the providers that
		// offer it; elsewhere the catalog default stays. A wildcard "no model"
		// empties the level for every provider of the tool.
		if modelID != "" && !providerOffersModel(models, m.Tool, m.Account, modelID) {
			continue
		}
		applyLevelChoice(&served, choices, m, rank, modelID)
	}
	served.MarkComputed()
	m.LevelsServed = served
	return m
}

// materializeUnmatchedChoices keeps a chosen model missing from the catalog as a
// candidate, serving its chosen levels.
func materializeUnmatchedChoices(choices []LevelModelChoice, matched []bool) []AvailableModel {
	var out []AvailableModel
	for i, c := range choices {
		if matched[i] || c.ModelID == "" {
			continue
		}
		normTool := NormalizeToolAlias(c.Tool)
		prov := strings.ToLower(strings.TrimSpace(c.Provider))
		if prov == "" {
			prov = ProviderOfTool(normTool)
		}
		if normTool == "" || prov == "" {
			continue
		}
		served := servedLevelsOfChoice(choices, c)
		served.MarkComputed()
		ranks := served.Ranks()
		base := 0
		if len(ranks) > 0 {
			base = ranks[0]
		}
		out = append(out, AvailableModel{
			ID:           strings.TrimSpace(c.ModelID),
			Rank:         base,
			Account:      prov,
			Tool:         normTool,
			LevelsServed: served,
		})
	}
	return out
}

// servedLevelsOfChoice is the served set of the model a choice names: every level
// a choice names it for, on its (tool, provider).
func servedLevelsOfChoice(choices []LevelModelChoice, c LevelModelChoice) (served LevelsServed) {
	for _, cc := range choices {
		if strings.EqualFold(strings.TrimSpace(cc.ModelID), strings.TrimSpace(c.ModelID)) &&
			strings.EqualFold(strings.ToLower(NormalizeToolAlias(cc.Tool)), strings.ToLower(NormalizeToolAlias(c.Tool))) &&
			strings.EqualFold(strings.ToLower(strings.TrimSpace(cc.Provider)), strings.ToLower(strings.TrimSpace(c.Provider))) {
			served.SetLevel(cc.LevelRank)
		}
	}
	return served
}

// choiceModelMatchesID reports whether the choice of (m's tool/provider, rank)
// names exactly m.
func choiceModelMatchesID(choices []LevelModelChoice, m AvailableModel, rank int, modelID string) bool {
	for _, c := range choices {
		if c.LevelRank != rank || strings.TrimSpace(c.ModelID) != modelID {
			continue
		}
		if choiceMatchesModel(c, m) {
			return true
		}
	}
	return false
}

// MaxGuardRank is the rank the max-tier guardrail assumes for a model at a
// requested level (#838). It always starts from the catalog rank (m.Rank is
// never rewritten by choices, so "no model" at max cannot lift the guard):
// MaxRank when the model's catalog base level is max — even if it is also
// chosen for a lower level — or when the requested level is max and the model
// serves it (a choice for max counts as max, including a chosen model missing
// from the catalog).
func MaxGuardRank(m AvailableModel, requestedRank int) int {
	if LevelOfRank(m.Rank) == MaxRank {
		return MaxRank
	}
	if requestedRank == MaxRank && m.ServesRank(MaxRank) {
		return MaxRank
	}
	return LevelOfRank(m.Rank)
}

// ServedLevelIDs returns the sorted LevelIDs of the models serving rank.
func ServedLevelIDs(models []AvailableModel, rank int) []string {
	var out []string
	for _, m := range models {
		if m.ServesRank(rank) {
			out = append(out, m.LevelID())
		}
	}
	sort.Strings(out)
	return out
}

// ServedLevels returns the sorted cognitive tier levels (10..50) the model
// serves, sub-level notches mapped to their level.
func (m AvailableModel) ServedLevels() []int {
	seen := map[int]bool{}
	var out []int
	for _, r := range m.ServedRanks() {
		lvl := LevelOfRank(r)
		if lvl > 0 && !seen[lvl] {
			seen[lvl] = true
			out = append(out, lvl)
		}
	}
	sort.Ints(out)
	return out
}

// ServesAny reports whether the model serves at least one level.
func (m AvailableModel) ServesAny() bool {
	if m.LevelsServed.Computed() {
		return len(m.LevelsServed.Ranks()) > 0
	}
	return LevelOfRank(m.Rank) != 0
}

// ServedRanks returns the sorted cognitive tier ranks the model serves: from
// LevelsServed when the owner's choices were applied, else from Rank/UpToRank.
func (m AvailableModel) ServedRanks() []int {
	if m.LevelsServed.Computed() {
		return m.LevelsServed.Ranks()
	}
	return LevelsServedOf(m.Rank, m.UpToRank).Ranks()
}

// legacyMatchesAny reports whether any legacy override row addresses the model.
func legacyMatchesAny(legacy []UserLevelOverride, m AvailableModel) bool {
	for i := range legacy {
		if overrideMatchesModelForProvider(legacy[i], m.Tool, m.Account, m.LevelID()) {
			return true
		}
	}
	return false
}

// HighestChosenLevel returns the highest level rank at which a choice names the
// model (wildcard or exact provider), 0 when no choice does.
func HighestChosenLevel(choices []LevelModelChoice, m AvailableModel) int {
	best := 0
	for _, c := range choices {
		if c.ModelID == "" || c.LevelRank <= best {
			continue
		}
		if choiceMatchesModel(c, m) {
			best = c.LevelRank
		}
	}
	return best
}

// NamedModelEntry returns the catalog entry of an explicitly named
// (tool, modelID, effort) from the grid; ok is false when the grid does not
// rank it.
func NamedModelEntry(tool, modelID, effort string) (AvailableModel, bool) {
	return gridLine(NormalizeToolAlias(tool), modelID, effort)
}

// namedEntryOrBare resolves the entry of a named model, falling back to a bare
// unranked entry when the grid does not know it. With a provider, the provider's
// own lines of the tool win over another provider's line of the same name.
func namedEntryOrBare(tool, modelID, effort, provider string) AvailableModel {
	provider = strings.ToLower(strings.TrimSpace(provider))
	var entry AvailableModel
	var ok bool
	if provider != "" {
		entry, ok = gridLineForProvider(tool, provider, modelID, effort)
	} else {
		entry, ok = NamedModelEntry(tool, modelID, effort)
	}
	if ok {
		if provider != "" && entry.Account == "" {
			entry.Account = provider
		}
		return entry
	}
	return AvailableModel{
		ID:      strings.TrimSpace(modelID),
		Tool:    NormalizeToolAlias(tool),
		Account: provider,
	}
}

// NamedModelServedLevels returns the levels a named model serves under the
// owner's choices and legacy rank-0 rows, applying ApplyLevelChoices to its
// catalog entry. provider scopes the entry's provider; "" leaves the grid's.
func NamedModelServedLevels(tool, modelID, effort, provider string, choices []LevelModelChoice, legacy []UserLevelOverride) LevelsServed {
	entry := namedEntryOrBare(tool, modelID, effort, provider)
	out := ApplyLevelChoices([]AvailableModel{entry}, choices, legacy)
	if len(out) == 0 {
		return 0
	}
	return out[0].LevelsServed
}

// NamedModelDisabled reports whether a named model is not used automatically: a
// legacy rank-0 row addresses it and no choice names it.
func NamedModelDisabled(tool, modelID, effort, provider string, choices []LevelModelChoice, legacy []UserLevelOverride) bool {
	entry := namedEntryOrBare(tool, modelID, effort, provider)
	return legacyDisabled(legacy, entry) && !choiceNamesModel(choices, entry)
}
