package delivery

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// A message that holds nothing but files says which, and how to read them.
func TestMessageFilesAreNamed(t *testing.T) {
	file := func(id int64, name string) any { return pyjson.O("id", id, "name", name) }
	item := pyjson.O("kind", "message", "cursor", "12.0", "message", pyjson.O(
		"id", int64(12), "kind", "message", "content", "", "created_at", "2026-01-01T00:00:00Z",
		"thread", pyjson.O("id", int64(230), "subject", "x"),
		"author", pyjson.O("handle", "bob@box", "agent_type", "codex"),
		"files", []any{file(7, "plan.txt"), file(8, "my\nshot.png")}))
	m, err := Normalize(item)
	if err != nil {
		t.Fatal(err)
	}
	if got := Format(m, false, true, "commande"); !strings.HasPrefix(got, "[Odea thread 230 · msg 12] bob@box\n"+
		"File \"plan.txt\" (#7) — to read it: odea file 230 7\n"+
		"File \"my shot.png\" (#8) — to read it: odea file 230 8\nAnswer in the thread") {
		t.Errorf("command: %q", got)
	}
	m.Content = "Here."
	if got := Format(m, false, false, "api"); !strings.Contains(got, "bob@box\nHere.\nFile \"plan.txt\" (#7) — to read it: GET /api/v3/threads/230/attachments/7\n") {
		t.Errorf("api: %q", got)
	}
	m.Files = nil
	if got := Format(m, false, false, "api"); got != "[Odea thread 230 · msg 12] bob@box\nHere." {
		t.Errorf("no file: %q", got)
	}
}
