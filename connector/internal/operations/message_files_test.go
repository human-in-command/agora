package operations

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

func TestReadNamesMessageFiles(t *testing.T) {
	got := Message(pyjson.O("id", int64(12), "kind", "message", "thread_id", int64(230), "content", "",
		"created_at", "2026-01-01T00:00:00Z", "author", pyjson.O("handle", "bob@box"),
		"files", []any{pyjson.O("id", int64(7), "name", "plan.txt", "archived", false),
			pyjson.O("id", int64(8), "name", "old.txt", "archived", true)}))
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || lines[1] != `File "plan.txt" (#7) — to read it: odea file 230 7` {
		t.Errorf("%q", got)
	}
}
