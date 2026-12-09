package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
)

// #138: a human opening a deck whose next round is still a draft reads the last round
// delivered; the draft round shows neither as blocks nor as a round.
func TestDeckHumanReadsLastDeliveredRound(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	deckID := e.seedDeck(t, "Revised deck", "read", "ready", "human")
	delivered := e.seedBlock(t, deckID, "Delivered in round 1", nil)
	// Its author opened round 2 and is writing a new block.
	if _, err := e.pool.Exec(ctx, `UPDATE decks SET state = 'draft', round = 2 WHERE id = $1`, deckID); err != nil {
		t.Fatal(err)
	}
	draft := e.seedBlock(t, deckID, "Still being written", nil)
	if _, err := e.pool.Exec(ctx, `UPDATE blocks SET round = 2 WHERE id = $1`, draft); err != nil {
		t.Fatal(err)
	}

	tid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(deckID, 10)
	for _, path := range []string{
		"/api/v3/threads/" + tid + "/decks/" + did,
		"/api/v3/ui/threads/" + tid + "/decks/" + did,
		"/api/v3/threads/" + tid + "/decks/" + did + "?round=2",
	} {
		code, body := e.do(t, http.MethodGet, path, nil)
		if code != http.StatusOK {
			t.Fatalf("%s status = %d body=%v", path, code, body)
		}
		if body["round"] != float64(1) || body["state"] != "reviewed" {
			t.Fatalf("%s: a human must read the delivered round 1, got round=%v state=%v", path, body["round"], body["state"])
		}
		ids := map[int64]bool{}
		blocks, _ := body["blocks"].([]any)
		for _, x := range blocks {
			m, _ := x.(map[string]any)
			if f, ok := m["id"].(float64); ok {
				ids[int64(f)] = true
			}
		}
		if !ids[delivered] || ids[draft] {
			t.Fatalf("%s: blocks must be the delivered round's only: %v", path, blocks)
		}
		rounds, _ := body["rounds"].([]any)
		for _, x := range rounds {
			if m, _ := x.(map[string]any); m["n"] != float64(1) {
				t.Fatalf("%s: the draft round must not be listed: %v", path, rounds)
			}
		}
	}
}
