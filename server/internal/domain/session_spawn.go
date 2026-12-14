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
