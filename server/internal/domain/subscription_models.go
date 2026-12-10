package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// Models belong to the subscription: the list one machine read serves every machine of
// the owner on the same subscription. A connector that knows its tool's subscription
// declares it (capabilities "subscription", a fingerprint of the account); without it, a
// machine keeps its own list. The account an installation is linked to is not enough: that
// link is made per provider, and two accounts of one provider must never mix.

// sharedModelsMaxAge is how much older than the latest list of its subscription a list may
// be and still be lent: a machine left off must not bring back withdrawn models for good.
const sharedModelsMaxAge = 7 * 24 * time.Hour

type modelEntry struct {
	id    string
	model declaredModel
	raw   json.RawMessage
}

type subscriptionModels struct {
	ids    []string
	byID   map[string]modelEntry
	latest time.Time
}

// ShareSubscriptionModels returns the installations of one owner with, for each, the models
// of its subscription: its own first, then those the other machines declare. A model one of
// them declares as not ZDR is not ZDR for all. The tool's own pick ("auto") is never lent,
// nor which model is a machine's default.
func ShareSubscriptionModels(insts []Installation) []Installation {
	out := append([]Installation(nil), insts...)
	docs := make([]map[string]json.RawMessage, len(out))
	keys := make([]string, len(out))
	groups := make(map[string]*subscriptionModels)
	for i, inst := range out {
		var doc map[string]json.RawMessage
		var sub string
		if json.Unmarshal(inst.Capabilities, &doc) != nil || json.Unmarshal(doc["subscription"], &sub) != nil {
			continue
		}
		if sub = strings.TrimSpace(sub); sub == "" {
			continue
		}
		docs[i], keys[i] = doc, strings.ToLower(NormalizeToolAlias(inst.Tool))+"|"+sub
		if groups[keys[i]] == nil {
			groups[keys[i]] = &subscriptionModels{byID: make(map[string]modelEntry)}
		}
		if g := groups[keys[i]]; inst.MeasuredAt != nil && inst.MeasuredAt.After(g.latest) {
			g.latest = *inst.MeasuredAt
		}
	}
	for i, inst := range out {
		g := groups[keys[i]]
		if g == nil || (inst.MeasuredAt != nil && g.latest.Sub(*inst.MeasuredAt) > sharedModelsMaxAge) {
			continue
		}
		for _, e := range modelEntries(docs[i]["models"]) {
			if isToolOwnPick(e.id) {
				continue
			}
			known, seen := g.byID[e.id]
			if !seen {
				g.ids = append(g.ids, e.id)
			}
			if !seen || (e.model.notZDR() && !known.model.notZDR()) {
				e.raw = withoutDefault(e.raw)
				g.byID[e.id] = e
			}
		}
	}
	for i := range out {
		g := groups[keys[i]]
		if g == nil {
			continue
		}
		var list []json.RawMessage
		own := make(map[string]bool)
		for _, e := range modelEntries(docs[i]["models"]) {
			own[e.id] = true
			if lent, ok := g.byID[e.id]; ok && lent.model.notZDR() && !e.model.notZDR() {
				e.raw = lent.raw
			}
			list = append(list, e.raw)
		}
		for _, id := range g.ids {
			if !own[id] {
				list = append(list, g.byID[id].raw)
			}
		}
		if len(list) == 0 {
			continue
		}
		models, err := json.Marshal(list)
		if err != nil {
			continue
		}
		docs[i]["models"] = models
		if caps, err := json.Marshal(docs[i]); err == nil {
			out[i].Capabilities = caps
		}
	}
	return out
}

func modelEntries(raw json.RawMessage) []modelEntry {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	out := make([]modelEntry, 0, len(list))
	for _, r := range list {
		if m, ok := parseDeclaredModel(r); ok {
			out = append(out, modelEntry{id: strings.ToLower(m.id), model: m, raw: r})
		}
	}
	return out
}

func withoutDefault(raw json.RawMessage) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj["default"] == nil {
		return raw
	}
	delete(obj, "default")
	if out, err := json.Marshal(obj); err == nil {
		return out
	}
	return raw
}
