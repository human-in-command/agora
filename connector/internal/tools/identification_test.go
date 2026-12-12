package tools

import (
	"slices"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
)

// The `agora` command hands the service only the identification variables the
// grammar lists (its hints): a session of a tool can only be designated by its
// variable if that variable is one of them.
func TestIdentificationVariablesAreGrammarHints(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, o := range all(t) {
		io, ok := o.(contract.IdentificationHints)
		if !ok {
			continue
		}
		for _, v := range io.IdentificationVariables() {
			declared[v] = true
			if !slices.Contains(g.Hints, v) {
				t.Errorf("%s identifies a session by %s, absent from the hints of the grammar", o.Name(), v)
			}
		}
	}
	for _, v := range []string{"CLAUDE_CODE_SESSION_ID", "ZCODE_SESSION_ID", "CODEX_THREAD_ID"} {
		if !declared[v] {
			t.Errorf("no adapter identifies a session by %s anymore: its hint in the grammar is stale", v)
		}
	}
}
