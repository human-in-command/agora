package zcode

// The model and reasoning level of a spawned conversation. The engine requires a
// level with any chosen model: session/create with a model without a level fails
// ("Reasoning level is required for account:…/GLM-5.3", observed on a spawn), and a
// model passed at creation loses its options anyway (the engine sets it again as a
// string). The holding therefore creates the session without a model, reads the
// settings returned by the creation (the engine's models, their levels, each one's
// default), then sets the model through session/setModel, object form WITH its
// level: the requested one if it is allowed for this model, otherwise the engine's
// default — the one it announces, otherwise the last of the list (its interface does
// the same). Pure functions.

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

// modelSelection: the selection to set through session/setModel for the requested
// model ("providerId/modelId", split at the first "/"; without "/": the only engine
// model with that name), according to the settings returned by session/create.
// Error: model absent from the settings, or ambiguous name.
func modelSelection(settings map[string]any, model, reasoning string) (map[string]any, error) {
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
		return nil, fmt.Errorf("model %s not found in engine", model)
	case len(foundSet) > 1:
		return nil, fmt.Errorf("model %s ambiguous: served by multiple providers", model)
	}
	ref := object(foundSet[0]["ref"])
	sel := map[string]any{"providerId": str(ref["providerId"]), "modelId": str(ref["modelId"])}
	r := object(foundSet[0]["reasoning"])
	allowed := levelValues(r["levels"])
	if len(allowed) == 0 {
		return sel, nil
	}
	level := reasoning
	if !contains(allowed, level) {
		level = str(r["defaultLevel"])
		if !contains(allowed, level) {
			level = allowed[len(allowed)-1]
		}
	}
	sel["options"] = map[string]any{"reasoningLevel": level}
	return sel, nil
}

// levelOnly: without a requested model, the level to set through
// session/setThoughtLevel — the requested level if allowed and different from the
// current one; "": nothing to set.
func levelOnly(settings map[string]any, reasoning string) string {
	t := object(settings["thoughtLevel"])
	if reasoning == "" || reasoning == str(t["current"]) ||
		!contains(levelValues(t["available"]), reasoning) {
		return ""
	}
	return reasoning
}
