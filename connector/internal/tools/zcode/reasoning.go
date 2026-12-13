package zcode

// The model and reasoning level of a spawned conversation. The engine requires a
// level with any chosen model: session/create with a model without a level fails
// ("Reasoning level is required for account:…/GLM-5.3", observed on a spawn), and a
// model passed at creation loses its options anyway (the engine sets it again as a
// string). The holding therefore creates the session without a model, reads the
// settings returned by the creation (the engine's models, their levels, each one's
// default), then sets the model through session/setModel, object form WITH its
// level:
//   - empty request: the engine's default (defaultLevel if allowed, otherwise the
//     last of the list);
//   - requested level present in allowed: used as is;
//   - requested level absent from allowed: never escalate to a costlier level —
//     binary models (disabled/enabled) map disabled/none to disabled and any other
//     effort to enabled; other models resolve on the ordered scale
//     disabled/none < minimal < low < medium < high < xhigh < max to the highest
//     allowed level at or below the requested one, or the lowest allowed level.
// Pure functions.

import (
	"fmt"
	"strings"
)

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// levelValues: the values of a list of levels ({value, label}).
func levelValues(v any) []string {
	var out []string
	for _, n := range list(v) {
		if s := str(object(n)["value"]); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// reasoningFallback describes a non-escalating fallback applied when a requested
// reasoning level is not offered by the model.
type reasoningFallback struct {
	Requested string
	Chosen    string
	Allowed   []string
	Reason    string
}

// effortRank orders known reasoning levels from least to most expensive.
func effortRank(level string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "disabled", "none":
		return 0, true
	case "minimal":
		return 1, true
	case "low":
		return 2, true
	case "medium":
		return 3, true
	case "high":
		return 4, true
	case "xhigh":
		return 5, true
	case "max":
		return 6, true
	default:
		return 0, false
	}
}

func isBinaryLevels(allowed []string) bool {
	return len(allowed) == 2 && contains(allowed, "disabled") && contains(allowed, "enabled")
}

// lowestAllowedLevel returns the allowed level with the lowest known rank on the
// ordered effort scale, or the first listed level when none has a known rank.
func lowestAllowedLevel(allowed []string) string {
	best := ""
	bestRank := 0
	hasRanked := false
	for _, lvl := range allowed {
		rank, ok := effortRank(lvl)
		if !ok {
			continue
		}
		if !hasRanked || rank < bestRank {
			best = lvl
			bestRank = rank
			hasRanked = true
		}
	}
	if hasRanked {
		return best
	}
	return allowed[0]
}

// chooseReasoningLevel picks the reasoning level to send to ZCode for a model
// advertising allowed levels and an optional engine defaultLevel.
//
// An empty request keeps the engine default (defaultLevel if allowed, otherwise
// the last element of allowed) without reporting a fallback. An allowed request
// is returned verbatim without a fallback. An unlisted request never escalates to
// a costlier level and returns a non-nil reasoningFallback describing the choice.
func chooseReasoningLevel(allowed []string, defaultLevel, requested string) (string, *reasoningFallback) {
	if len(allowed) == 0 {
		return "", nil
	}
	if requested == "" {
		if contains(allowed, defaultLevel) {
			return defaultLevel, nil
		}
		return allowed[len(allowed)-1], nil
	}
	if contains(allowed, requested) {
		return requested, nil
	}
	if isBinaryLevels(allowed) {
		chosen := "enabled"
		norm := strings.ToLower(strings.TrimSpace(requested))
		if norm == "disabled" || norm == "none" {
			chosen = "disabled"
		}
		return chosen, &reasoningFallback{
			Requested: requested,
			Chosen:    chosen,
			Allowed:   allowed,
			Reason:    "binary reasoning model (disabled/enabled)",
		}
	}
	reqRank, ok := effortRank(requested)
	if !ok {
		chosen := lowestAllowedLevel(allowed)
		return chosen, &reasoningFallback{
			Requested: requested,
			Chosen:    chosen,
			Allowed:   allowed,
			Reason:    "unrecognized requested level; using lowest allowed",
		}
	}
	best := ""
	bestRank := -1
	for _, lvl := range allowed {
		rank, ranked := effortRank(lvl)
		if ranked && rank <= reqRank && rank > bestRank {
			best = lvl
			bestRank = rank
		}
	}
	if best != "" {
		return best, &reasoningFallback{
			Requested: requested,
			Chosen:    best,
			Allowed:   allowed,
			Reason:    "highest allowed level at or below requested",
		}
	}
	chosen := lowestAllowedLevel(allowed)
	return chosen, &reasoningFallback{
		Requested: requested,
		Chosen:    chosen,
		Allowed:   allowed,
		Reason:    "no allowed level at or below requested; using lowest allowed",
	}
}

// modelSelection: the selection to set through session/setModel for the requested
// model ("providerId/modelId", split at the first "/"; without "/": the only engine
// model with that name), according to the settings returned by session/create.
// Error: model absent from the settings, or ambiguous name.
func modelSelection(settings map[string]any, model, reasoning string) (map[string]any, *reasoningFallback, error) {
	pid, mid, withProvider := strings.Cut(model, "/")
	if !withProvider {
		pid, mid = "", model
	}
	var foundSet []map[string]any
	for _, e := range list(object(settings["model"])["available"]) {
		ref := object(object(e)["ref"])
		if str(ref["modelId"]) == mid && (!withProvider || str(ref["providerId"]) == pid) {
			foundSet = append(foundSet, object(e))
		}
	}
	switch {
	case len(foundSet) == 0:
		return nil, nil, fmt.Errorf("model %s not found in engine", model)
	case len(foundSet) > 1:
		return nil, nil, fmt.Errorf("model %s ambiguous: served by multiple providers", model)
	}
	ref := object(foundSet[0]["ref"])
	sel := map[string]any{"providerId": str(ref["providerId"]), "modelId": str(ref["modelId"])}
	r := object(foundSet[0]["reasoning"])
	allowed := levelValues(r["levels"])
	if len(allowed) == 0 {
		return sel, nil, nil
	}
	level, fb := chooseReasoningLevel(allowed, str(r["defaultLevel"]), reasoning)
	sel["options"] = map[string]any{"reasoningLevel": level}
	return sel, fb, nil
}

// levelOnly: without a requested model, the level to set through
// session/setThoughtLevel — resolved with the same non-escalating fallback as
// modelSelection; "": nothing to set (empty request, no available levels, or the
// resolved level already equals the current one).
func levelOnly(settings map[string]any, reasoning string) (string, *reasoningFallback) {
	if reasoning == "" {
		return "", nil
	}
	t := object(settings["thoughtLevel"])
	allowed := levelValues(t["available"])
	if len(allowed) == 0 {
		return "", nil
	}
	chosen, fb := chooseReasoningLevel(allowed, str(t["defaultLevel"]), reasoning)
	if chosen == "" || chosen == str(t["current"]) {
		return "", fb
	}
	return chosen, fb
}
