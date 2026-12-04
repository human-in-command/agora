package shim

import (
	"testing"

	"agora/connector"
	"agora/connector/internal/grammar"
)

// `agora travail` and `agora bloc` write, but their reading operations
// (`travail liste|lire`, `bloc lire`) pass for a sub-agent, like the other
// reads; their writes stay refused. The operation is read through the
// grammar's analysis, not from the first word found: an option value that
// equals "lire" does not make a read.
func TestSubagentReadOperations(t *testing.T) {
	g, err := grammar.Load(poste.Grammaire)
	if err != nil {
		t.Fatal(err)
	}
	written := func(argv []string, name string) bool { return g.Writing(name, argv) }
	for _, c := range []struct {
		cmd     string
		refused bool
	}{
		{"agora travail liste 88", false},
		{"agora travail lire 88 7 --archives", false},
		{"agora --json travail lire 88 7", false},
		{"agora bloc lire 88 412", false},
		{"agora bloc lire 88 412 --versions", false},
		{"agora -s ab12 bloc lire 88 412", false},
		{"agora travail ouvrir 88 --titre Plan", true},
		{"agora bloc ajouter 88 7 <<'FIN'\ntexte\nFIN", true},
		{"agora bloc modifier 88 412 --version 3 --legende lire", true},
		{"agora bloc --legende lire modifier 88 412 --version 3", true},
		{"agora bloc archiver 88 412 --version 3", true},
		{"agora bloc remarque 88 412 <<'FIN'\nflou\nFIN", true},
		{"agora bloc lire", true}, // unreadable: fail closed, like a write
		{"agora fil 88", false},
		{"agora ecrire 88 <<'FIN'\nx\nFIN", true},
	} {
		data := map[string]any{"agent_id": "a1", "tool_name": "Bash", "tool_input": map[string]any{"command": c.cmd}}
		if got := SubagentRefusal(data, written) != ""; got != c.refused {
			t.Errorf("%q : refusé %v, attendu %v", c.cmd, got, c.refused)
		}
	}
}
