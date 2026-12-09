package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// itemIDs collects the ids of a list response's items.
func itemIDs(body map[string]any) map[int64]map[string]any {
	out := map[int64]map[string]any{}
	items, _ := body["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if f, ok := m["id"].(float64); ok {
			out[int64(f)] = m
		}
	}
	return out
}

// #130: a deck the human already received stays in their lists while its author
// revises it in a later round; a first draft stays hidden.
func TestDeckRevisedInLaterRoundStaysListed(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	review := "to_review"

	revised := e.seedDeck(t, "Revised deck", "decide", "ready", "human")
	e.seedBlock(t, revised, "Option A", &review)
	firstDraft := e.seedDeck(t, "First draft", "read", "draft", "human")
	e.seedBlock(t, firstDraft, "Body", nil)

	// The human filed the delivered deck; its author then opened round 2 and added a block.
	if _, err := e.pool.Exec(ctx, `INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment, max_block_id)
		VALUES ($1, $2, $3, $3, $3, 'decided', (SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $2))`,
		e.userID, revised, e.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE decks SET state = 'draft', round = 2 WHERE id = $1`, revised); err != nil {
		t.Fatal(err)
	}
	e.seedBlock(t, revised, "Option B, round 2", &review)
	e.clock.Set(e.now.Add(2 * time.Hour))

	code, body := e.do(t, http.MethodGet, "/api/v3/ui/documents?view=all&limit=200", nil)
	if code != http.StatusOK {
		t.Fatalf("documents status = %d body=%v", code, body)
	}
	all := itemIDs(body)
	item, ok := all[revised]
	if !ok {
		t.Fatalf("a deck revised in round 2 left the human's list: %v", body)
	}
	if item["state"] != "filed" {
		t.Fatalf("the revised deck must stay where the human left it (filed), got %v", item["state"])
	}
	if _, ok := all[firstDraft]; ok {
		t.Fatalf("a first draft must stay hidden: %v", body)
	}

	code, body = e.do(t, http.MethodGet, "/api/v3/ui/documents?view=filed&limit=200", nil)
	if code != http.StatusOK {
		t.Fatalf("filed documents status = %d body=%v", code, body)
	}
	if _, ok := itemIDs(body)[revised]; !ok {
		t.Fatalf("the revised deck must stay among the filed ones: %v", body)
	}

	tid := strconv.FormatInt(e.threadID, 10)
	code, body = e.do(t, http.MethodGet, "/api/v3/ui/threads/"+tid+"/decks?limit=200", nil)
	if code != http.StatusOK {
		t.Fatalf("thread decks status = %d body=%v", code, body)
	}
	decks := itemIDs(body)
	if _, ok := decks[revised]; !ok {
		t.Fatalf("the thread's deck list must keep the revised deck: %v", body)
	}
	if _, ok := decks[firstDraft]; ok {
		t.Fatalf("the thread's deck list must hide a first draft: %v", body)
	}
}
