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
// owner's level override when it gives a positive rank (an added model
// included, as ApplyUserLevelOverrides does), else the grid. A
// disabled override (rank 0) does not lower the model. known is false when
// neither ranks it.
func EffectiveModelRank(tool, modelID string, overrides []UserLevelOverride) (rank int, known bool) {
	if strings.TrimSpace(modelID) == "" {
		return 0, false
	}
	ids := []string{modelID, CanonicalModelID(modelID)}
	for _, id := range ids {
		if ov, ok := LookupUserLevelOverride(overrides, tool, id); ok && ov.Rank > 0 {
			return ov.Rank, true
		}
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
// final model: its effective rank when the owner's settings or the catalog
// rank it. A model nobody ranks counts as MaxRank only in the Anthropic
// family, the only one with a max model (Fable), so an unknown or prefixed
// Claude id never slips under the threshold; an unlisted Opus, Sonnet or
// Haiku stays below. Any other unranked model (cursor "auto", "grok-build",
// a Mistral or OpenCode model) and a blank model (the tool's own default,
// undeclared) rank 0.
func GuardModelRank(tool, modelID string, overrides []UserLevelOverride) int {
	if strings.TrimSpace(modelID) == "" {
		return 0
	}
	if r, ok := EffectiveModelRank(tool, modelID, overrides); ok {
		return r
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
// concrete model ID, and optional reasoning effort, honoring per-user level
// overrides first and falling back to the grid. Returns "" when
// the model is unknown or explicitly disabled by a user override.
func ResolveSessionLevel(tool, modelID, effort string, overrides []UserLevelOverride) string {
	rank, _ := sessionRank(NormalizeToolAlias(tool), modelID, effort, overrides)
	return LevelRoles[LevelOfRank(rank)]
}

// sessionRank is the rank behind ResolveSessionLevel, 0 when unknown or disabled.
// A model served at several levels by effort follows the entry of its effort,
// with the settings of that entry only.
func sessionRank(normTool, modelID, effort string, overrides []UserLevelOverride) (rank int, disabled bool) {
	rank, _, disabled = sessionModel(normTool, modelID, effort, overrides)
	return rank, disabled
}

// sessionModel resolves the effective base rank and optional up_to upper rank
// of (normTool, modelID, effort). When a user override matches, upToRank is 0
// so the single-tier override takes precedence.
func sessionModel(normTool, modelID, effort string, overrides []UserLevelOverride) (rank, upToRank int, disabled bool) {
	m := strings.TrimSpace(modelID)
	if m == "" {
		return 0, 0, false
	}
	eff := strings.ToLower(strings.TrimSpace(effort))
	withEffort := ""
	if eff != "" && !strings.HasSuffix(strings.ToLower(m), "-"+eff) {
		withEffort = m + "-" + eff
	}
	if withEffort != "" {
		if ov, ok := LookupUserLevelOverride(overrides, normTool, withEffort); ok {
			return ov.Rank, 0, ov.Rank == 0
		}
	}
	if entry, ok := effortVariant(normTool, m, eff); ok {
		if ov, has := LookupUserLevelOverride(overrides, entry.Tool, entry.LevelID()); has {
			return ov.Rank, 0, ov.Rank == 0
		}
		return entry.Rank, entry.UpToRank, false
	}
	if ov, ok := LookupUserLevelOverride(overrides, normTool, m); ok {
		return ov.Rank, 0, ov.Rank == 0
	}
	line, _ := gridLine(normTool, m, eff)
	return line.Rank, line.UpToRank, false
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
