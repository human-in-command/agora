package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// #801: the deck handlers build their human state as a named type now; the wire
// shape of human_state.comment must not move with them. A read row always answers
// a string, empty when the reader wrote no comment; only a deck with no read row
// for that human answers null.
func TestDeckHumanStateCommentShape(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()

	review := "to_review"
	noRow := e.seedDeck(t, "No read row", "decide", "ready", "human")
	e.seedBlock(t, noRow, "Option A", &review)
	noComment := e.seedDeck(t, "Read without comment", "decide", "ready", "human")
	e.seedBlock(t, noComment, "Option A", &review)
	withComment := e.seedDeck(t, "Read with comment", "decide", "ready", "human")
	e.seedBlock(t, withComment, "Option A", &review)

	if _, err := e.pool.Exec(ctx, `INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment, max_block_id)
		VALUES ($1, $2, $3, $3, $3, NULL, (SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $2))`,
		e.userID, noComment, e.now.Add(time.Hour)); err != nil {
		t.Fatalf("seed deck_reads without comment: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment, max_block_id)
		VALUES ($1, $2, $3, $3, $3, 'decided', (SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $2))`,
		e.userID, withComment, e.now.Add(time.Hour)); err != nil {
		t.Fatalf("seed deck_reads with comment: %v", err)
	}

	// deck_reads.filed_comment is a closed list: NULL, 'read', 'unopened', 'decided'.
	want := map[int64]any{noRow: nil, noComment: "", withComment: "decided"}
	tid := strconv.FormatInt(e.threadID, 10)

	// The detail path reads one deck's state.
	for deckID, expect := range want {
		path := "/api/v3/threads/" + tid + "/decks/" + strconv.FormatInt(deckID, 10)
		code, body := e.do(t, http.MethodGet, path, nil)
		if code != http.StatusOK {
			t.Fatalf("%s status = %d body=%v", path, code, body)
		}
		state, ok := body["human_state"].(map[string]any)
		if !ok {
			t.Fatalf("%s: human_state is not an object: %v", path, body["human_state"])
		}
		if state["comment"] != expect {
			t.Fatalf("%s: human_state.comment = %#v, want %#v", path, state["comment"], expect)
		}
	}

	// The list path reads them in bulk.
	code, body := e.do(t, http.MethodGet, "/api/v3/ui/threads/"+tid+"/decks?limit=200", nil)
	if code != http.StatusOK {
		t.Fatalf("thread decks status = %d body=%v", code, body)
	}
	listed := itemIDs(body)
	if len(listed) != len(want) {
		t.Fatalf("the list must carry the three decks, got %v", body)
	}
	for deckID, expect := range want {
		item, ok := listed[deckID]
		if !ok {
			t.Fatalf("deck %d missing from the list: %v", deckID, body)
		}
		state, ok := item["human_state"].(map[string]any)
		if !ok {
			t.Fatalf("deck %d: human_state is not an object: %v", deckID, item["human_state"])
		}
		if state["comment"] != expect {
			t.Fatalf("deck %d in the list: human_state.comment = %#v, want %#v", deckID, state["comment"], expect)
		}
	}
}
