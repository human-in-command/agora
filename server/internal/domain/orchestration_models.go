package domain

import (
	"strings"
	"time"
)

// Model identity, ranking and provider rules.

// CanonicalModelID strips what wraps a model family name so ranking sees the
// model itself: an account or provider path ("account:zai-plan/GLM-5.3"), a
// vendor prefix ("anthropic.claude-fable-5-2", "us.anthropic.claude-...") and
// a version suffix after ':' ("...-v1:0"). Lowercase; "" for a blank id.
func CanonicalModelID(modelID string) string {
	s := BareModelID(modelID)
	if i := strings.IndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	for _, family := range []string{"claude-", "gemini-", "gpt-", "glm-"} {
		if i := strings.Index(s, family); i > 0 {
			s = s[i:]
			break
		}
	}
	return s
}

// EffectiveModelRank returns the rank of (tool, modelID) for its owner: the
// highest level a per-level choice names it for, else the grid. Legacy rank-0
// rows do not lower the model. known is false when neither ranks it.
func EffectiveModelRank(tool, modelID string, choices []LevelModelChoice, legacy []UserLevelOverride) (rank int, known bool) {
	if strings.TrimSpace(modelID) == "" {
		return 0, false
	}
	ids := []string{modelID, CanonicalModelID(modelID)}
	normTool := NormalizeToolAlias(tool)
	for _, id := range ids {
		for _, c := range choices {
			if c.ModelID == "" || c.LevelRank <= rank {
				continue
			}
			if strings.EqualFold(NormalizeToolAlias(c.Tool), normTool) &&
				(strings.EqualFold(strings.TrimSpace(c.ModelID), strings.TrimSpace(id)) ||
					BareModelID(c.ModelID) == BareModelID(id)) {
				rank = c.LevelRank
				known = true
			}
		}
	}
	if known {
		return rank, true
	}
	for _, id := range ids {
		if r := ModelRank(tool, id); r > 0 {
			return r, true
		}
	}
	return 0, false
}

// belowMaxClaudeFamilies are the Anthropic families with no max model, with
// Claude Code's aliases for them: an unlisted version of one of them (an
// older claude-opus-4-x) is below the max tier. Fable, the max family, is
// not listed.
var belowMaxClaudeFamilies = []string{"claude-opus", "claude-sonnet", "claude-haiku", "opus", "sonnet", "haiku"}

// GuardModelRank is the rank the max-tier guardrail assumes for a launch's
// final model at the requested level (#838): MaxGuardRank of the model's catalog
// entry under the owner's per-level choices — the catalog rank always counts,
// and a choice for level max counts as max when max is requested. A model
// nobody ranks counts as MaxRank only in the Anthropic family, the only one
// with a max model (Fable), so an unknown or prefixed Claude id never slips
// under the threshold; an unlisted Opus, Sonnet or Haiku stays below. Any
// other unranked model (cursor "auto", "grok-build", a Mistral or OpenCode
// model) and a blank model (the tool's own default, undeclared) rank 0.
func GuardModelRank(tool, modelID, effort string, requestedRank int, choices []LevelModelChoice, legacy []UserLevelOverride) int {
	if strings.TrimSpace(modelID) == "" {
		return 0
	}
	if entry, ok := NamedModelEntry(tool, modelID, effort); ok {
		eff := ApplyLevelChoices([]AvailableModel{entry}, choices, legacy)
		if len(eff) > 0 {
			return MaxGuardRank(eff[0], requestedRank)
		}
	}
	if r, ok := EffectiveModelRank(tool, modelID, choices, legacy); ok {
		return MaxGuardRank(AvailableModel{ID: modelID, Rank: r, Tool: NormalizeToolAlias(tool)}, requestedRank)
	}
	raw := strings.ToLower(modelID)
	name := CanonicalModelID(modelID)
	if i := strings.LastIndex(name, "anthropic."); i >= 0 {
		name = name[i+len("anthropic."):]
	}
	anthropic := strings.HasPrefix(name, "claude-") || strings.HasPrefix(name, "fable") || strings.Contains(raw, "anthropic")
	if !anthropic {
		return 0
	}
	for _, family := range belowMaxClaudeFamilies {
		if strings.HasPrefix(name, family) {
			return 0
		}
	}
	return MaxRank
}

// ModelRank returns the rank the grid gives a model, 0 when no line matches it.
func ModelRank(tool, modelID string) int {
	line, _ := gridLine(tool, modelID, "")
	return line.Rank
}

// LevelOfRank returns the arbitration level a catalog rank serves: itself for
// an exact level, the level right above it for a sub-level notch (rank+1), or
// 0 if the rank is outside automatic arbitration.
func LevelOfRank(rank int) int {
	if _, ok := LevelRoles[rank]; ok {
		return rank
	}
	if _, ok := LevelRoles[rank+SubLevelNotch]; ok {
		return rank + SubLevelNotch
	}
	return 0
}

// ResolveSessionLevel returns the canonical Odea cognitive tier slug
// ("basic", "standard", "advanced", "expert", "max") for a session's tool,
// concrete model ID, and optional reasoning effort, honoring the owner's
// per-level choices first and falling back to the grid. Returns "" when the
// model is unknown or disabled by a legacy rank-0 row no choice lifts.
func ResolveSessionLevel(tool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride) string {
	normTool := NormalizeToolAlias(tool)
	if NamedModelDisabled(normTool, modelID, effort, "", choices, legacy) {
		return ""
	}
	entry, ok := NamedModelEntry(normTool, modelID, effort)
	if !ok {
		return ""
	}
	if lvl := HighestChosenLevel(choices, entry); lvl > 0 {
		return LevelRoles[lvl]
	}
	return LevelRoles[LevelOfRank(entry.Rank)]
}

// sessionRank is the catalog rank behind a session's model, 0 when unknown or
// disabled by a legacy rank-0 row no choice lifts.
func sessionRank(normTool, modelID, effort string, choices []LevelModelChoice, legacy []UserLevelOverride) (rank int, disabled bool) {
	if strings.TrimSpace(modelID) == "" {
		return 0, false
	}
	entry, ok := NamedModelEntry(normTool, modelID, effort)
	if !ok {
		return 0, false
	}
	if NamedModelDisabled(normTool, modelID, effort, entry.Account, choices, legacy) {
		return 0, true
	}
	return entry.Rank, false
}

// NormalizeToolAlias maps common CLI tool aliases to their canonical Odea tool name.
func NormalizeToolAlias(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if canonical, ok := toolAliases[strings.ToLower(trimmed)]; ok {
		return canonical
	}
	return trimmed
}

// ProviderOfTool resolves the provider name for a known CLI tool.
func ProviderOfTool(tool string) string {
	return providerOfTool[strings.ToLower(NormalizeToolAlias(tool))]
}

// OpenRouterFreeRouter is OpenRouter's Free Models Router: each request goes to a
// free model available at call time, so a level given to it does not go stale as
// one given to a `:free` model does when that model leaves the free tier. The
// grid names it "free" (server/models/opencode.json): a line carries no path,
// and what the machine declares completes it.
const OpenRouterFreeRouter = "openrouter/openrouter/free"

// OfferModelAllowed reports whether a machine-offered model identifier may be
// selected for a provider whose catalog comes from the host offer. OpenRouter
// and Kilo Gateway serve only their free identifiers, a `:free` model or the
// provider's free router, and Requesty only its zero-cost whitelist models:
// the zero-cost rule the OpenCode connector holds a spawn to. OpenCode Zen
// requires the `opencode/<model>` identifier.
// The bare names the grid gives these providers are not launchable as such, so
// they are held out until completed by a machine's declared catalog.
func OfferModelAllowed(provider, modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if m == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openrouter":
		return strings.HasSuffix(m, ":free") || m == OpenRouterFreeRouter
	case "kilo":
		return kiloOfferAllowed(m)
	case "requesty":
		return requestyOfferAllowed(m)
	case "opencode":
		return strings.HasPrefix(m, "opencode/") && len(m) > len("opencode/")
	case "local":
		i := strings.IndexByte(m, '/')
		return i > 0 && !strings.HasSuffix(m, "/")
	}
	return true
}

// CautionFactor returns the provider caution multiplier tied to quota polling cadence.
func CautionFactor(provider string) float64 {
	if strings.ToLower(strings.TrimSpace(provider)) == "anthropic" {
		return AnthropicCaution
	}
	return DefaultCaution
}

// BareModelID normalizes a model identifier to lowercase and strips any
// leading provider or account prefix before the last slash (e.g.
// "account:zai-plan/GLM-5.3" -> "glm-5.3").
func BareModelID(modelID string) string {
	s := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
		s = s[idx+1:]
	}
	return s
}

func bareModelID(modelID string) string {
	return BareModelID(modelID)
}

// ScopesForModel returns the quota scopes applicable to a (tool, model, provider)
// tuple, ordered from account-wide ("") to model-family scope.
func ScopesForModel(tool, modelID, provider string) []string {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = ProviderOfTool(tool)
	}
	m := bareModelID(modelID)
	switch prov {
	case "anthropic":
		switch {
		case strings.HasPrefix(m, "claude-fable"):
			return []string{"", "fable"}
		case strings.HasPrefix(m, "claude-opus"):
			return []string{"", "opus"}
		case strings.HasPrefix(m, "claude-sonnet"):
			return []string{"", "sonnet"}
		default:
			return []string{""}
		}
	case "google":
		if strings.HasPrefix(m, "claude-") || strings.HasPrefix(m, "gpt-") {
			return []string{"", "claude-gpt"}
		}
		return []string{"", "gemini"}
	default:
		return []string{""}
	}
}

// ClassifyInFlightSession classifies an open session as "active", "idle", or "dormant".
func ClassifyInFlightSession(inTurn bool, activityState string, startedAt, lastMessageAt *time.Time, now time.Time) string {
	if inTurn || strings.EqualFold(strings.TrimSpace(activityState), "working") || strings.EqualFold(strings.TrimSpace(activityState), "travaille") {
		return "active"
	}
	if now.IsZero() {
		return "dormant"
	}
	if startedAt != nil {
		age := now.Sub(*startedAt)
		if age >= 0 && age <= ActiveBirthWindow {
			return "active"
		}
	}
	for _, ts := range []*time.Time{lastMessageAt, startedAt} {
		if ts != nil {
			age := now.Sub(*ts)
			if age >= 0 && age <= WarmSessionWindow {
				return "idle"
			}
		}
	}
	return "dormant"
}
