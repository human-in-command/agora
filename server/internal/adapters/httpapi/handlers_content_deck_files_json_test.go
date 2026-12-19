package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// TestDeckFileJSONWireShape pins the answer of a file deposit: without a thread
// message, with a new one, and with the file grouped into the previous one. The
// expected envelope was produced by the map-based encoder before the answer
// became a typed struct; the block itself is pinned by the block tests.
func TestDeckFileJSONWireShape(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	author := domain.ActorIdentity{AgentID: 1, Name: "agent-a", Machine: "m1", AgentType: "claude"}
	block := blockToJSON(domain.Block{ID: 30, DeckID: 10, ThreadID: 20, Position: 2, Round: 2, Version: 1, Type: "attachment", AttachmentID: goldenI64(7), Author: author, CreatedAt: ts, UpdatedAt: ts})
	rawBlock, err := json.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		in   deckFileResponse
		want string
	}{
		"no_line":  {deckFileToJSON(block, 2, 0, false), `{"block":` + string(rawBlock) + `,"round":2}`},
		"new_line": {deckFileToJSON(block, 2, 9, false), `{"block":` + string(rawBlock) + `,"line":{"grouped":false,"id":9},"round":2}`},
		"grouped":  {deckFileToJSON(block, 2, 9, true), `{"block":` + string(rawBlock) + `,"line":{"grouped":true,"id":9},"round":2}`},
	}
	for name, c := range cases {
		raw, err := json.Marshal(c.in)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != c.want {
			t.Errorf("%s: deck file JSON changed\n got: %s\nwant: %s", name, raw, c.want)
		}
	}
}
