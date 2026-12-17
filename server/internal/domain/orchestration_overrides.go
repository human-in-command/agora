package domain

import (
	"sort"
	"strings"
	"time"
)

// Legacy per-user level overrides and level candidate evaluation.
//
// #838 replaced the old per-model rank overrides (user_level_overrides, one
// rank per model) with per-level model choices (user_level_model_choices, see
// level_choices.go). The old table is still read for its rank-0 rows only
// ("not used automatically"), which are never written again; positive ranks
// were backfilled into the choices by migration 000057 and are no longer
// read here.

// UserLevelOverride is a legacy row of user_level_overrides. Only Rank == 0
// is still read (the model is not used automatically, until a choice names
// it); positive ranks were backfilled into user_level_model_choices (#838).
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
	// ServesRanks are the cognitive tier ranks the model serves under the
	// owner's per-level choices (the catalog range plus chosen levels, minus
	// levels taken by another chosen model or emptied).
	ServesRanks []int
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

// IsValidLevelRank reports whether rank is one of the 5 canonical cognitive
// tier ranks (10..50) a per-level model choice may address.
func IsValidLevelRank(rank int) bool {
	_, ok := LevelRoles[rank]
	return ok
}

// LegacyOverrideMatches reports whether a legacy override row addresses the
// same tool, provider and model, including legacy provider-less and bare IDs.
func LegacyOverrideMatches(ov UserLevelOverride, tool, provider, modelID string) bool {
	return overrideMatchesModelForProvider(ov, tool, provider, modelID)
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

// EvaluateLevelCandidates evaluates the catalog under the owner's per-level
// choices for a given cognitive tier rank, annotating each candidate with its
// eligibility, winner status, and structured reason (best_quota, runner_up,
// saturated, backup_provider, suspended, manual_only, unknown_filling,
// disabled, zdr_excluded, out_of_catalog). catalog is the raw catalog; the
// choices and legacy rank-0 rows are applied here, so every reader gets the
// same served set (#838).
func (a Arbiter) EvaluateLevelCandidates(
	catalog []AvailableModel,
	choices []LevelModelChoice,
	legacy []UserLevelOverride,
	accounts map[string]QuotaAccount,
	rank int,
	choice *ArbitrationChoice,
	inCatalog func(tool, modelID string) bool,
) []LevelCandidate {
	effective := ApplyLevelChoices(catalog, choices, legacy)

	type placed struct {
		LevelCandidate
		place LaunchPlace
		model AvailableModel
	}
	out := make([]placed, 0, len(effective))
	for _, m := range effective {
		named := choiceNamesModel(choices, m)
		disabled := legacyDisabled(legacy, m) && !named
		// A legacy-disabled model still shows, with reason "disabled", when its
		// catalog default would have served the rank.
		shown := m.ServesRank(rank) || (disabled && LevelsServedOf(m.Rank, m.UpToRank).Has(rank))
		if !shown {
			continue
		}
		it := levelEvalItem{model: m, defaultRank: m.Rank, overridden: named || legacyMatchesAny(legacy, m), disabled: disabled}
		cand := a.levelCandidateOf(it, accounts, choice, inCatalog)
		out = append(out, placed{cand, a.placeOfModel(it.model, accounts), it.model})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Selected != out[j].Selected {
			return out[i].Selected
		}
		if out[i].Eligible != out[j].Eligible {
			return out[i].Eligible
		}
		if out[i].Eligible && out[j].Eligible {
			// the same order as the choice itself (compareCandidates, #970)
			if c := a.compareCandidates(out[i].model, out[j].model, out[i].place, out[j].place, rank, true); c != 0 {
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
// choice state.
type levelEvalItem struct {
	model       AvailableModel
	defaultRank int
	overridden  bool
	disabled    bool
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
		ServesRanks: m.ServedLevels(),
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
