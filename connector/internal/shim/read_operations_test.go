package shim

import (
	"testing"

	"agora/connector"
	"agora/connector/internal/grammar"
)

// `odea travail` and `odea bloc` write, but their reading operations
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
		{"odea travail liste 88", false},
		{"odea travail lire 88 7 --archives", false},
		{"odea --json travail lire 88 7", false},
		{"odea bloc lire 88 412", false},
		{"odea bloc lire 88 412 --versions", false},
		{"odea -s ab12 bloc lire 88 412", false},
		{"odea travail ouvrir 88 --titre Plan", true},
		{"odea bloc ajouter 88 7 <<'FIN'\ntexte\nFIN", true},
		{"odea bloc modifier 88 412 --version 3 --legende lire", true},
		{"odea bloc --legende lire modifier 88 412 --version 3", true},
		{"odea bloc archiver 88 412 --version 3", true},
		{"odea bloc remarque 88 412 <<'FIN'\nflou\nFIN", true},
		{"odea bloc lire", true}, // unreadable: fail closed, like a write
		{"odea fil 88", false},
		{"odea ecrire 88 <<'FIN'\nx\nFIN", true},
	} {
		data := map[string]any{"agent_id": "a1", "tool_name": "Bash", "tool_input": map[string]any{"command": c.cmd}}
		if got := SubagentRefusal(data, written) != ""; got != c.refused {
			t.Errorf("%q : refusé %v, attendu %v", c.cmd, got, c.refused)
		}
	}
}
