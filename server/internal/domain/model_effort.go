package domain

import (
	"fmt"
	"strings"
)

// effortOrder ranks the reasoning efforts from the lightest to the heaviest.
var effortOrder = map[string]int{"low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5}

// LevelID is the identifier of a candidate in the owner's level settings and in
// the level views: SettingsID when one model serves several levels by effort,
// else the model ID.
func (m AvailableModel) LevelID() string {
	if m.SettingsID != "" {
		return m.SettingsID
	}
	return m.ID
}

// effortVariant returns the grid line of (tool, modelID) at a given reasoning effort when
// that effort has a line of its own, with its own settings.
func effortVariant(tool, modelID, effort string) (AvailableModel, bool) {
	line, ok := gridLine(tool, modelID, effort)
	if !ok || line.SettingsID == "" {
		return AvailableModel{}, false
	}
	if want := NormalizeToolAlias(tool); want != "" && !strings.EqualFold(line.Tool, want) {
		return AvailableModel{}, false
	}
	return line, true
}

// EffortVariantRank returns the rank of a model at an effort that has its own
// catalog entry. A per-level choice naming that entry for level max counts as
// max; a legacy rank-0 row does not lower it. ok is false when the effort
// changes nothing to the model's rank.
func EffortVariantRank(tool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride) (rank int, ok bool) {
	entry, ok := effortVariant(tool, modelID, effort)
	if !ok {
		return 0, false
	}
	if lvl := HighestChosenLevel(choices, entry); lvl == MaxRank {
		return MaxRank, true
	}
	return entry.Rank, true
}

// ContinuationRank returns the level a running session is at, to pick a
// successor of the same level; 0 when unknown. The owner's per-level choices
// count, but never raise the session to max.
func ContinuationRank(tool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride) int {
	normTool := NormalizeToolAlias(tool)
	base := 0
	if entry, ok := NamedModelEntry(normTool, modelID, effort); ok {
		if lvl := LevelOfRank(entry.Rank); lvl > 0 {
			base = lvl
		}
		if lvl := HighestChosenLevel(choices, entry); lvl > 0 && lvl < MaxRank {
			return lvl
		}
	}
	return base
}

// SuccessorRank is the level a successor is picked at: the one named for it, else the
// level of the launch while the session still runs its model (launchLevel, see
// LaunchLevelKept; never max), else the level of the model the session runs now.
func SuccessorRank(named int, launchLevel, tool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride) int {
	if named > 0 {
		return named
	}
	if rank := RankOfLaunchLevel(launchLevel); rank > 0 {
		return rank
	}
	return ContinuationRank(tool, modelID, effort, choices, legacy)
}

// LevelFallback states that a launch did not get the level it asked for.
// Obtained is "" when the model that will run has no level.
type LevelFallback struct {
	Requested string `json:"requested"`
	Obtained  string `json:"obtained"`
	Reason    string `json:"reason"`
}

// NewLevelFallback compares the level requested with the one the resolved
// (tool, model, effort) gives under the owner's per-level choices; nil when
// they match or when the model's served levels cover requestedRank. reason
// says why.
func NewLevelFallback(requestedRank int, tool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride, reason string) *LevelFallback {
	requested := LevelRoles[requestedRank]
	if requested == "" {
		return nil
	}
	served := NamedModelServedLevels(tool, modelID, effort, "", choices, legacy)
	if served.Computed() && served.Has(requestedRank) {
		return nil
	}
	// The obtained level is the model's base level ("" when a legacy rank-0
	// row disables it), as before: the up_to range stays part of its defaults.
	obtained := ""
	if ranks := served.Ranks(); len(ranks) == 0 {
		obtained = ""
	} else if entry, ok := NamedModelEntry(tool, modelID, effort); ok {
		obtained = LevelRoles[LevelOfRank(entry.Rank)]
	}
	if obtained == requested {
		return nil
	}
	if reason = strings.TrimSpace(reason); reason == "" {
		reason = "no model of this level is available"
	}
	return &LevelFallback{Requested: requested, Obtained: obtained, Reason: reason}
}

// Line says the fallback in one sentence; "" for none.
func (f *LevelFallback) Line() string {
	if f == nil || f.Requested == "" {
		return ""
	}
	obtained := f.Obtained
	if obtained == "" {
		obtained = "an unranked model"
	}
	return fmt.Sprintf("Level %s requested, %s obtained: %s.", f.Requested, obtained, f.Reason)
}

var unavailableReasonWords = map[string]string{
	"saturated":            "subscription saturated",
	"suspended":            "subscription suspended",
	"manual_only":          "subscription reserved for manual use",
	"unknown_filling":      "subscription whose usage is unknown",
	"unknown_availability": "local endpoint availability unknown",
	"local_unavailable":    "local endpoint unavailable",
	"local_busy":           "local endpoint busy",
	"local_full":           "local endpoint has no free slots",
	"quota_paused":         "free account paused after a quota refusal",
	"supervised":           "supervised subscription, for no known project",
	"disabled":             "disabled in the level settings",
	"zdr_excluded":         "no zero data retention",
	"out_of_catalog":       "not offered on this machine",
}

// LevelUnavailableReason says why none of the candidates of a level was taken.
// When the machine offers no model of the level at all, it gives one short
// sentence; any other reason keeps the full list of candidates.
func LevelUnavailableReason(candidates []LevelCandidate) string {
	if len(candidates) == 0 {
		return "no model is ranked at this level"
	}
	allOffCatalog := true
	for _, c := range candidates {
		if c.Reason != "out_of_catalog" {
			allOffCatalog = false
			break
		}
	}
	if allOffCatalog {
		return "no model of this level on this machine"
	}
	parts := make([]string, 0, len(candidates))
	for _, c := range candidates {
		why := unavailableReasonWords[c.Reason]
		if why == "" {
			why = "not chosen"
		}
		parts = append(parts, c.ModelID+" ("+why+")")
	}
	return strings.Join(parts, "; ")
}
