package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// A panel holds a title and two texts, with a single decision: the contents follow the
// block that opens it, and an edited content asks the decision again.
func TestPanelHoldsSeveralContents(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	deckID := e.seedDeck(t, "Panels", "decide", "ready", "human")

	add := func(in app.AddBlockInput) domain.Block {
		t.Helper()
		in.Type = "text"
		b, err := e.content.AddBlock(ctx, e.operator, e.threadID, deckID, in)
		if err != nil {
			t.Fatalf("add %q: %v", in.Content, err)
		}
		return b
	}
	opening := add(app.AddBlockInput{Content: "## C", Choices: domain.DefaultDeckChoices()})
	first := add(app.AddBlockInput{Content: "First", Panel: &opening.ID})
	next := add(app.AddBlockInput{Content: "Next panel"})
	second := add(app.AddBlockInput{Content: "Second", Panel: &opening.ID}) // joins the panel, not the end of the deck

	if _, err := e.content.AddBlock(ctx, e.operator, e.threadID, deckID, app.AddBlockInput{
		Type: "text", Content: "x", Panel: &opening.ID, Choices: domain.DefaultDeckChoices(),
	}); err == nil {
		t.Error("a content must not take choices of its own")
	}

	base := fmt.Sprintf("/api/v3/ui/threads/%d", e.threadID)
	type seen struct {
		order   string
		byID    map[int64]map[string]any
		waiting float64
	}
	read := func() seen {
		t.Helper()
		code, body := e.do(t, http.MethodGet, fmt.Sprintf("%s/decks/%d", base, deckID), nil)
		if code != http.StatusOK {
			t.Fatalf("read deck: %d %v", code, body)
		}
		out := seen{byID: map[int64]map[string]any{}}
		out.waiting, _ = body["to_review"].(float64)
		var order []string
		blocks, _ := body["blocks"].([]any)
		for _, x := range blocks {
			b, _ := x.(map[string]any)
			id := int64(b["id"].(float64))
			out.byID[id] = b
			order = append(order, fmt.Sprint(b["content"]))
		}
		out.order = strings.Join(order, ", ")
		return out
	}
	send := func(method, path string, body map[string]any, want int) map[string]any {
		t.Helper()
		code, out := e.do(t, method, base+path, body)
		if code != want {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}

	s := read()
	if s.order != "## C, First, Second, Next panel" {
		t.Errorf("order: %s", s.order)
	}
	if s.byID[opening.ID]["heading_only"] != false || s.byID[opening.ID]["panel"] != nil {
		t.Errorf("opening block: %v", s.byID[opening.ID])
	}
	if s.byID[second.ID]["panel"] != float64(opening.ID) || s.byID[second.ID]["status"] != nil {
		t.Errorf("content: %v", s.byID[second.ID])
	}
	if s.waiting != 1 {
		t.Errorf("decisions awaited: %v, want 1", s.waiting)
	}

	// the panel moves as a whole, a content only inside it
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/move", first.ID), map[string]any{"after": next.ID}, http.StatusUnprocessableEntity)
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/move", first.ID), map[string]any{"after": second.ID}, http.StatusOK)
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/move", opening.ID), map[string]any{"after": next.ID}, http.StatusOK)
	if s = read(); s.order != "Next panel, ## C, Second, First" {
		t.Errorf("order after the moves: %s", s.order)
	}

	// decided, then a content is edited: the decision is asked again
	version := func(id int64) any { return read().byID[id]["version"] }
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/status", opening.ID), map[string]any{"status": "kept", "version": version(opening.ID)}, http.StatusOK)
	if s = read(); s.byID[opening.ID]["status"] != "kept" || s.waiting != 0 {
		t.Errorf("decided: %v, %v awaited", s.byID[opening.ID]["status"], s.waiting)
	}
	send(http.MethodPatch, fmt.Sprintf("/blocks/%d", second.ID), map[string]any{"content": "Second, better", "version": version(second.ID)}, http.StatusOK)
	s = read()
	previous, _ := s.byID[opening.ID]["previous_verdict"].(map[string]any)
	if s.byID[opening.ID]["status"] != "to_review" || s.waiting != 1 || previous["status"] != "kept" {
		t.Errorf("after the edit: %v, %v awaited, previous %v", s.byID[opening.ID]["status"], s.waiting, previous)
	}

	// the contents leave and come back with the block that opens the panel
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/archive", opening.ID), map[string]any{"version": version(opening.ID)}, http.StatusOK)
	if s = read(); s.order != "Next panel" {
		t.Errorf("order once archived: %s", s.order)
	}
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/restore", first.ID), map[string]any{}, http.StatusConflict)
	send(http.MethodPost, fmt.Sprintf("/blocks/%d/restore", opening.ID), map[string]any{}, http.StatusOK)
	if s = read(); s.order != "Next panel, ## C, Second, better, First" {
		t.Errorf("order once restored: %s", s.order)
	}
}
