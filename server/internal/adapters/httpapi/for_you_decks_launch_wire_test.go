package httpapi

import (
	"encoding/json"
	"testing"

	"odea/server/internal/domain"
)

// The tests of this file prove that the typed For You documents and decks, and
// the typed launch offers, write the same JSON as the decoded maps they
// replaced. The former values are produced the way the former helpers did.

func formerDeckInboxItemsToMaps(items []deckInboxItemJSON) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		m := rawMapToDecoded(anyToRawMap(item))
		if m != nil {
			m["id"] = item.ID
			m["thread_id"] = item.ThreadID
		}
		out = append(out, m)
	}
	return out
}

func rawMapToDecoded(m map[string]json.RawMessage) (out map[string]any) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func TestForYouDeckItemsWire(t *testing.T) {
	t.Parallel()
	seen := "2026-12-05T10:00:00Z"
	items := []deckInboxItemJSON{
		{ID: 1, ThreadID: 10, Title: "A <b> & é", AttachedThreads: []string{"x"}, SeenAt: seen, PreviewAttachmentIDs: []int64{}},
		{ID: 2, ThreadID: 11, PreviewAttachmentIDs: []int64{4, 5}, HasText: true},
	}
	former := formerDeckInboxItemsToMaps(items)
	setItemSpaces(former[0], domain.SpaceSet{Keys: []string{"work"}})
	setItemSpaces(former[1], domain.SpaceSet{AllSpaces: true})
	items[0].setSpaces(domain.SpaceSet{Keys: []string{"work"}})
	items[1].setSpaces(domain.SpaceSet{AllSpaces: true})
	assertSameJSONValue(t, "decks", former, items)
	if got := items[0].spaceSet(); len(got.Keys) != 1 || got.Keys[0] != "work" {
		t.Errorf("spaceSet = %+v", got)
	}
}

func TestLaunchOfferCapabilitiesAndModelsWire(t *testing.T) {
	t.Parallel()
	caps := map[string]json.RawMessage{
		"models": json.RawMessage(`["m1", " m2 ", {"id":"m3","z":1.50,"a":"<x>&","n":null}, {"label":"no id"}, 5]`),
		"extra":  json.RawMessage(`{"z":[1e3,2],"a":"<b>"}`),
		"nul":    json.RawMessage(`null`),
	}
	formerModels := []any{"m1", "m2", rawMapToDecoded(anyToRawMap(map[string]any{"id": "m3", "z": 1.5, "a": "<x>&", "n": nil}))}
	assertSameWire(t, "models", formerModels, extractLaunchOfferModels(caps))
	assertSameWire(t, "capabilities", rawMapToDecoded(caps), canonicalRawMap(caps))
	assertSameWire(t, "nil capabilities", rawMapToDecoded(nil), canonicalRawMap(nil))
	assertSameWire(t, "no models", []any{}, extractLaunchOfferModels(nil))
}
