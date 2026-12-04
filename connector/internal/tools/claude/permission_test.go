package claude

import (
	"strings"
	"testing"
)

// The call held by the dialog is the last tool_use of the main thread without a
// tool_result.
func TestTranscriptPermission(t *testing.T) {
	lines := []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"tool_use","id":"s1","name":"Bash","input":{"command":"sous-agent"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"j'envoie"},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"envoyer --a moi@exemple.org","description":"Envoi"}}]}}`,
	}
	o, d, ok := TranscriptPermission(`{"coupé` + "\n" + strings.Join(lines, "\n"))
	if !ok || o != "Bash" || d != "envoyer --a moi@exemple.org" {
		t.Fatalf("(%q, %q, %v)", o, d, ok)
	}
	// Everything has its answer: nothing.
	done := strings.Join(append(lines, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2"}]}}`), "\n")
	if _, _, ok := TranscriptPermission(done); ok {
		t.Fatal("tout est répondu : rien à dire")
	}
}

func TestPermissionContainerAndOtherTools(t *testing.T) {
	agent := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a1","name":"Agent","input":{"prompt":"long"}}]}}`
	o, d, ok := TranscriptPermission(agent)
	if !ok || o != "Agent" || d != "" {
		t.Fatalf("conteneur : (%q, %q, %v)", o, d, ok)
	}
	edit := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"e1","name":"Edit","input":{"file_path":"/x/y.go","old_string":"a"}}]}}`
	if o, d, _ := TranscriptPermission(agent + "\n" + edit); o != "Edit" || d != "/x/y.go" {
		t.Fatalf("edit : (%q, %q)", o, d)
	}
	mcp := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"m1","name":"mcp__x__y","input":{"a":1}}]}}`
	if o, d, _ := TranscriptPermission(mcp); o != "mcp__x__y" || d != `{"a": 1}` {
		t.Fatalf("mcp : (%q, %q)", o, d)
	}
}
