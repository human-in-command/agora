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

// effortVariant returns the catalog entry that serves (tool, modelID) from a
// given reasoning effort up: the heaviest one the effort reaches. The effort may
// be the suffix of the model ID. A blank tool matches any.
func effortVariant(tool, modelID, effort string) (AvailableModel, bool) {
	m := strings.ReplaceAll(CanonicalModelID(modelID), ".", "-")
	eff := strings.ToLower(strings.TrimSpace(effort))
	if i := strings.LastIndexByte(m, '-'); i > 0 && effortOrder[m[i+1:]] > 0 {
		if eff == "" {
			eff = m[i+1:]
		}
		m = m[:i]
	}
	if m == "" || effortOrder[eff] == 0 {
		return AvailableModel{}, false
	}
	wantTool := NormalizeToolAlias(tool)
	var best AvailableModel
	found := false
	for _, entry := range BuiltinModelCatalog {
		if entry.SettingsID == "" || (wantTool != "" && !strings.EqualFold(entry.Tool, wantTool)) {
			continue
		}
		id := strings.ReplaceAll(strings.ToLower(entry.ID), ".", "-")
		if m != id && !strings.HasPrefix(m, id+"-") {
			continue
		}
		need := effortOrder[entry.Effort]
		if effortOrder[eff] >= need && (!found || need > effortOrder[best.Effort]) {
			best, found = entry, true
		}
	}
	return best, found
}

// EffortVariantRank returns the rank of a model at an effort that has its own
// catalog entry, ranked with the owner's settings of that entry. A disabled
// setting (rank 0) does not lower it. ok is false when the effort changes
// nothing to the model's rank.
func EffortVariantRank(tool, modelID, effort string, overrides []UserLevelOverride) (rank int, ok bool) {
	entry, ok := effortVariant(tool, modelID, effort)
	if !ok {
		return 0, false
	}
	if ov, has := LookupUserLevelOverride(overrides, entry.Tool, entry.LevelID()); has && ov.Rank > 0 {
		return ov.Rank, true
	}
	return entry.Rank, true
}

// ContinuationRank returns the level a running session is at, to pick a
// successor of the same level; 0 when unknown. The owner's settings count, but
// never raise the session to max.
func ContinuationRank(tool, modelID, effort string, overrides []UserLevelOverride) int {
	base := 0
	if r, _ := sessionRank(NormalizeToolAlias(tool), modelID, effort, nil); r > 0 {
		base = LevelOfRank(r)
	}
	if r, _ := sessionRank(NormalizeToolAlias(tool), modelID, effort, overrides); r > 0 {
		if lvl := LevelOfRank(r); lvl > 0 && lvl < MaxRank {
			return lvl
		}
	}
	return base
}

// LevelFallback states that a launch did not get the level it asked for.
// Obtained is "" when the model that will run has no level.
type LevelFallback struct {
	Requested string `json:"requested"`
	Obtained  string `json:"obtained"`
	Reason    string `json:"reason"`
}

// NewLevelFallback compares the level requested with the one the resolved
// (tool, model, effort) gives; nil when they match. reason says why.
func NewLevelFallback(requestedRank int, tool, modelID, effort string, overrides []UserLevelOverride, reason string) *LevelFallback {
	requested := LevelRoles[requestedRank]
	obtained := ResolveSessionLevel(tool, modelID, effort, overrides)
	if requested == "" || obtained == requested {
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
	"saturated":       "subscription saturated",
	"backup_provider": "backup provider",
	"suspended":       "subscription suspended",
	"manual_only":     "subscription reserved for manual use",
	"disabled":        "disabled in the level settings",
	"zdr_excluded":    "no zero data retention",
	"out_of_catalog":  "not offered on this machine",
}

// LevelUnavailableReason says why none of the candidates of a level was taken.
func LevelUnavailableReason(candidates []LevelCandidate) string {
	if len(candidates) == 0 {
		return "no model is ranked at this level"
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
