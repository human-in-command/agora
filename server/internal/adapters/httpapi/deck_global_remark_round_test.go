package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// #134: a global remark takes the deck's current round, and the open ones of earlier
// rounds still show in a later round.
func TestDeckGlobalRemarkKeepsItsRound(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	deckID := e.seedDeck(t, "Global remarks", "read", "ready", "human")
	e.seedBlock(t, deckID, "Body", nil)
	if _, err := e.pool.Exec(ctx, `UPDATE decks SET round = 3 WHERE id = $1`, deckID); err != nil {
		t.Fatal(err)
	}
	// Two remarks stored in round 1 by the old insert: one open, one resolved.
	var openOld, resolvedOld int64
	for _, x := range []struct {
		body     string
		resolved bool
		id       *int64
	}{{"Old open remark", false, &openOld}, {"Old resolved remark", true, &resolvedOld}} {
		var resolvedAt any
		if x.resolved {
			resolvedAt = e.now
		}
		if err := e.pool.QueryRow(ctx, `
			INSERT INTO block_remarks (block_id, deck_id, thread_id, round, body, by_agent, at, resolved_at)
			VALUES (NULL, $1, $2, 1, $3, $4, $5, $6) RETURNING id
		`, deckID, e.threadID, x.body, e.humanID, e.now, resolvedAt).Scan(x.id); err != nil {
			t.Fatal(err)
		}
	}
	e.clock.Set(e.now.Add(time.Hour))

	tid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(deckID, 10)
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/remarks", map[string]any{"body": "New global remark"})
	if code != http.StatusCreated {
		t.Fatalf("add global remark status = %d body=%v", code, body)
	}
	rm, _ := body["remark"].(map[string]any)
	if rm == nil || rm["round"] != float64(3) {
		t.Fatalf("a new global remark must take the deck's round (3): %v", body)
	}
	newID := int64(rm["id"].(float64))

	code, body = e.do(t, http.MethodGet, "/api/v3/ui/threads/"+tid+"/decks/"+did, nil)
	if code != http.StatusOK {
		t.Fatalf("get deck status = %d body=%v", code, body)
	}
	seen := map[int64]bool{}
	gr, _ := body["global_remarks"].([]any)
	for _, x := range gr {
		m, _ := x.(map[string]any)
		if f, ok := m["id"].(float64); ok {
			seen[int64(f)] = true
		}
	}
	if !seen[newID] {
		t.Fatalf("the round-3 global remark must show in round 3: %v", gr)
	}
	if !seen[openOld] {
		t.Fatalf("an open global remark of round 1 must show in round 3: %v", gr)
	}
	if seen[resolvedOld] {
		t.Fatalf("a resolved global remark of round 1 must not show in round 3: %v", gr)
	}
}
