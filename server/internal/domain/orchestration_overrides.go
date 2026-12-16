package domain

import (
	"sort"
	"strings"
	"time"
)

// Per-user level overrides and level candidate evaluation.

// UserLevelOverride records an operator's explicit tier assignment for a
// (tool, provider, model_id) tuple. Provider "" applies to any provider of tool.
// Rank 0 disables the model from automatic arbitration.
type UserLevelOverride struct {
	OwnerUserID int64
	Tool        string
	Provider    string
	ModelID     string
	Rank        int
	UpdatedAt   time.Time
}

// LevelCandidate describes a (tool, model) candidate evaluated for one
// cognitive tier in the model-selection overview.
type LevelCandidate struct {
	Tool        string
	ModelID     string
	Provider    string
	Rank        int
	DefaultRank int
	// Filling is how full its subscription is, nil without a reading.
	Filling *float64
	// Pace is the pace of its subscription's longest window, nil without a reading.
	Pace       *float64
	Saturated  bool
	Selected   bool
	Eligible   bool
	Overridden bool
	Reason     string
}

// IsValidOverrideRank reports whether rank is allowed in user_level_overrides
// (0 = disabled, or one of the 5 canonical cognitive tier ranks 10..50).
func IsValidOverrideRank(rank int) bool {
	if rank == 0 {
		return true
	}
	_, ok := LevelRoles[rank]
	return ok
}

func overrideMatchesModel(ov UserLevelOverride, tool, modelID string) bool {
	return overrideMatchesModelForProvider(ov, tool, "", modelID)
}

func overrideMatchesModelForProvider(ov UserLevelOverride, tool, provider, modelID string) bool {
	ovTool := strings.ToLower(NormalizeToolAlias(ov.Tool))
	mTool := strings.ToLower(NormalizeToolAlias(tool))
	if ovTool == "" || mTool == "" || ovTool != mTool {
		return false
	}
	ovProv := strings.ToLower(strings.TrimSpace(ov.Provider))
	mProv := strings.ToLower(strings.TrimSpace(provider))
	if ovProv != "" && mProv != "" && ovProv != mProv {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(ov.ModelID), strings.TrimSpace(modelID)) {
		return true
	}
	ovBare := BareModelID(ov.ModelID)
	mBare := BareModelID(modelID)
	return ovBare != "" && ovBare == mBare
}

// OverrideMatchesModelForProvider reports whether an existing override addresses the
// same tool, provider, and model, including legacy provider-less and bare IDs.
func OverrideMatchesModelForProvider(ov UserLevelOverride, tool, provider, modelID string) bool {
	return overrideMatchesModelForProvider(ov, tool, provider, modelID)
}

// LookupUserLevelOverride returns the matching override for (tool, modelID), if any.
func LookupUserLevelOverride(overrides []UserLevelOverride, tool, modelID string) (UserLevelOverride, bool) {
	return LookupUserLevelOverrideForProvider(overrides, tool, "", modelID)
}

// LookupUserLevelOverrideForProvider returns the matching override for
// (tool, provider, modelID), preferring an exact provider match over a wildcard
// (provider == "") override.
func LookupUserLevelOverrideForProvider(overrides []UserLevelOverride, tool, provider, modelID string) (UserLevelOverride, bool) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	var fallback *UserLevelOverride
	for i := range overrides {
		ov := &overrides[i]
		if !overrideMatchesModelForProvider(*ov, tool, prov, modelID) {
			continue
		}
		ovProv := strings.ToLower(strings.TrimSpace(ov.Provider))
		if prov != "" && ovProv == prov {
			return *ov, true
		}
		if fallback == nil && ovProv == "" {
			fallback = ov
		} else if fallback == nil && prov == "" {
			fallback = ov
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return UserLevelOverride{}, false
}

// ApplyUserLevelOverrides applies per-user rank overrides to a slice of
// candidate models. Models overridden to rank 0 are excluded (disabled); models
// overridden to a positive rank are moved to that rank. When includeExtra is
// true, positive-rank overrides not already present in models are appended.
func ApplyUserLevelOverrides(models []AvailableModel, overrides []UserLevelOverride, includeExtra bool) []AvailableModel {
	if len(overrides) == 0 {
		out := make([]AvailableModel, len(models))
		copy(out, models)
		return out
	}
	matchedOverride := make([]bool, len(overrides))
	out := make([]AvailableModel, 0, len(models)+len(overrides))
	for _, m := range models {
		matched, idx := bestOverrideFor(overrides, m)
		if matched != nil {
			matchedOverride[idx] = true
			if matched.Rank == 0 {
				continue
			}
			m.Rank = matched.Rank
			m.UpToRank = 0
		}
		out = append(out, m)
	}
	if includeExtra {
		out = append(out, unmatchedOverrideModels(overrides, matchedOverride)...)
	}
	return out
}

// bestOverrideFor picks the override that applies to a model, preferring the
// one naming its provider; it returns the override's index, -1 when none.
func bestOverrideFor(overrides []UserLevelOverride, m AvailableModel) (*UserLevelOverride, int) {
	var matched *UserLevelOverride
	matchedIdx := -1
	for i := range overrides {
		if !overrideMatchesModelForProvider(overrides[i], m.Tool, m.Account, m.LevelID()) {
			continue
		}
		ovProv := strings.ToLower(strings.TrimSpace(overrides[i].Provider))
		if matched == nil || (ovProv != "" && strings.EqualFold(ovProv, m.Account)) {
			matched = &overrides[i]
			matchedIdx = i
			if ovProv != "" && strings.EqualFold(ovProv, m.Account) {
				break
			}
		}
	}
	return matched, matchedIdx
}

// unmatchedOverrideModels materializes the unmatched positive overrides as
// extra catalog entries.
func unmatchedOverrideModels(overrides []UserLevelOverride, matchedOverride []bool) []AvailableModel {
	var out []AvailableModel
	for i, ov := range overrides {
		if matchedOverride[i] || ov.Rank <= 0 {
			continue
		}
		normTool := NormalizeToolAlias(ov.Tool)
		prov := strings.ToLower(strings.TrimSpace(ov.Provider))
		if prov == "" {
			prov = ProviderOfTool(normTool)
		}
		if normTool == "" || prov == "" {
			continue
		}
		out = append(out, AvailableModel{
			ID:      strings.TrimSpace(ov.ModelID),
			Rank:    ov.Rank,
			Account: prov,
			Tool:    normTool,
		})
	}
	return out
}

// EvaluateLevelCandidates evaluates all catalog (and overridden) models for a
// given cognitive tier rank, annotating each candidate with its eligibility,
// winner status, and structured reason (best_quota, runner_up, saturated,
// backup_provider, suspended, manual_only, unknown_filling, disabled, zdr_excluded, out_of_catalog).
func (a Arbiter) EvaluateLevelCandidates(
	catalog []AvailableModel,
	overrides []UserLevelOverride,
	accounts map[string]QuotaAccount,
	rank int,
	choice *ArbitrationChoice,
	inCatalog func(tool, modelID string) bool,
) []LevelCandidate {
	items, matchedOverride := a.levelEvalItems(catalog, overrides, rank)
	items = append(items, levelEvalExtraItems(overrides, matchedOverride, rank)...)

	type placed struct {
		LevelCandidate
		place LaunchPlace
	}
	out := make([]placed, 0, len(items))
	for _, it := range items {
		cand := a.levelCandidateOf(it, accounts, choice, inCatalog)
		out = append(out, placed{cand, a.placeOfModel(it.model, accounts)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Selected != out[j].Selected {
			return out[i].Selected
		}
		if out[i].Eligible != out[j].Eligible {
			return out[i].Eligible
		}
		if out[i].Eligible && out[j].Eligible {
			if c := out[i].place.Compare(out[j].place); c != 0 {
				return c < 0
			}
		}
		return out[i].ModelID < out[j].ModelID
	})
	list := make([]LevelCandidate, 0, len(out))
	for _, c := range out {
		list = append(list, c.LevelCandidate)
	}
	return list
}

// levelEvalItem is one model considered for a tier, with its default rank and
// override state.
type levelEvalItem struct {
	model       AvailableModel
	defaultRank int
	overridden  bool
	disabled    bool
}

// levelEvalItems applies the overrides to the catalog models serving the rank.
func (a Arbiter) levelEvalItems(catalog []AvailableModel, overrides []UserLevelOverride, rank int) ([]levelEvalItem, []bool) {
	matchedOverride := make([]bool, len(overrides))
	var items []levelEvalItem
	for _, m := range catalog {
		defRank := m.Rank
		effRank := m.Rank
		overridden := false
		disabled := false
		matched, idx := bestOverrideFor(overrides, m)
		if matched != nil {
			matchedOverride[idx] = true
			overridden = true
			if matched.Rank == 0 {
				disabled = true
			} else {
				effRank = matched.Rank
			}
		}
		if disabled {
			if m.ServesRank(rank) {
				m.Rank = 0
				m.UpToRank = 0
				items = append(items, levelEvalItem{model: m, defaultRank: defRank, overridden: true, disabled: true})
			}
			continue
		}
		if overridden {
			m.Rank = effRank
			m.UpToRank = 0
		}
		if m.ServesRank(rank) {
			items = append(items, levelEvalItem{model: m, defaultRank: defRank, overridden: overridden})
		}
	}
	return items, matchedOverride
}

// levelEvalExtraItems materializes the unmatched overrides serving the rank.
func levelEvalExtraItems(overrides []UserLevelOverride, matchedOverride []bool, rank int) []levelEvalItem {
	var items []levelEvalItem
	for i, ov := range overrides {
		if matchedOverride[i] || ov.Rank <= 0 || LevelOfRank(ov.Rank) != rank {
			continue
		}
		normTool := NormalizeToolAlias(ov.Tool)
		prov := strings.ToLower(strings.TrimSpace(ov.Provider))
		if prov == "" {
			prov = ProviderOfTool(normTool)
		}
		if normTool == "" || prov == "" {
			continue
		}
		items = append(items, levelEvalItem{
			model: AvailableModel{
				ID:      strings.TrimSpace(ov.ModelID),
				Rank:    ov.Rank,
				Account: prov,
				Tool:    normTool,
			},
			defaultRank: 0,
			overridden:  true,
		})
	}
	return items
}

// levelCandidateOf builds the annotated candidate of one evaluated model.
func (a Arbiter) levelCandidateOf(it levelEvalItem, accounts map[string]QuotaAccount, choice *ArbitrationChoice, inCatalog func(tool, modelID string) bool) LevelCandidate {
	m := it.model
	sat := a.isSaturatedModel(m, accounts)
	cand := LevelCandidate{
		Tool:        m.Tool,
		ModelID:     m.LevelID(),
		Provider:    m.Account,
		Rank:        m.Rank,
		DefaultRank: it.defaultRank,
		Filling:     a.fillingOfModel(m, accounts),
		Pace:        a.paceOfModel(m, accounts),
		Saturated:   sat,
		Overridden:  it.overridden,
	}
	switch {
	case it.disabled:
		cand.Reason = "disabled"
	case a.Suspended[m.Account]:
		cand.Reason = "suspended"
	case a.ManualOnly[m.Account]:
		cand.Reason = "manual_only"
	case a.LocalUnavailable[m.Account] != "":
		cand.Reason = a.LocalUnavailable[m.Account]
	case a.QuotaPaused[m.Account]:
		cand.Reason = "quota_paused"
	case a.Unknown[m.Account]:
		cand.Reason = "unknown_filling"
	case a.Supervised[m.Account]:
		cand.Reason = "supervised"
	case a.zdrExcluded(m.Account):
		cand.Reason = "zdr_excluded"
	case inCatalog != nil && !inCatalog(m.Tool, m.ID):
		cand.Reason = "out_of_catalog"
	default:
		cand.Eligible = true
		if choice != nil &&
			strings.EqualFold(choice.Model.Tool, m.Tool) &&
			strings.EqualFold(choice.Model.Account, m.Account) &&
			BareModelID(choice.Model.LevelID()) == BareModelID(m.LevelID()) {
			cand.Selected = true
			cand.Reason = "best_quota"
		} else if sat {
			cand.Reason = "saturated"
		} else {
			cand.Reason = "runner_up"
		}
	}
	return cand
}
