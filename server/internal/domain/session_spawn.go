package domain

import "encoding/json"

// ParseActionLaunchLevel extracts the level a spawn action asked for from its
// JSON parameters: the "level" slug (or numeric string) wins, then the
// integer "rank". It returns "" when the launch named no level, which is how
// an imposed model reads. The result is the canonical tier slug.
func ParseActionLaunchLevel(paramsRaw []byte) string {
	if len(paramsRaw) == 0 {
		return ""
	}
	var params struct {
		Level string `json:"level"`
		Rank  int    `json:"rank"`
	}
	if json.Unmarshal(paramsRaw, &params) != nil {
		return ""
	}
	if rank, ref := ParseLevel(params.Level); ref == nil && rank > 0 {
		return LevelRoles[LevelOfRank(rank)]
	}
	if params.Rank > 0 {
		return LevelRoles[LevelOfRank(params.Rank)]
	}
	return ""
}

// LaunchLevelKept is the level a session's successor takes back from the launch of the
// session: the one its launch asked for, while the session still runs the model and the
// effort of that launch (as DetectLaunchConfigDrift reads them: "gemini-4-neon-high"
// and "gemini-4-neon" at high are the same); "" when the launch named no level, or when
// the model or the effort has changed since (the level then follows the model,
// ContinuationRank). A launch that recorded no model of its own (none, or the tool's own
// pick) cannot be told from a changed one, so it keeps nothing; and max is never kept:
// it is never taken back on its own. model and effort are those the session runs now.
func LaunchLevelKept(tool, model, effort string, launchParams []byte) string {
	level := ParseActionLaunchLevel(launchParams)
	if RankOfLaunchLevel(level) == 0 {
		return ""
	}
	var launched struct {
		Model     string `json:"model"`
		Reasoning string `json:"reasoning"`
	}
	if json.Unmarshal(launchParams, &launched) != nil {
		return ""
	}
	if IsToolOwnPick(launched.Model) {
		return ""
	}
	if DetectLaunchConfigDrift(tool, launched.Model, launched.Reasoning, model, effort) != nil {
		return ""
	}
	return level
}

// RankOfLaunchLevel is the rank a successor is picked at for a kept launch level: 0 for
// none, and for max, which is never taken back on its own.
func RankOfLaunchLevel(level string) int {
	rank, ref := ParseLevel(level)
	if ref != nil || rank <= 0 || rank >= MaxRank {
		return 0
	}
	return rank
}
