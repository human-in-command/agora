package shim

import (
	"os"
	"testing"

	"agora/connector"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// The witnesses produced once by `agora-hook` (Python): the analysis of the
// Bash line and the refusal of a sub-agent's writes.
func TestWitnessesBeforeTool(t *testing.T) {
	b, err := os.ReadFile("testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	v, _ := pyjson.Load(b)
	g, err := grammar.Load(poste.Grammaire)
	if err != nil {
		t.Fatal(err)
	}
	written := func(argv []string, n string) bool { return g.Writing(n, argv) }
	for _, x := range pyjson.List(pyjson.Obj(v).Get("cas")) {
		c := pyjson.Obj(x)
		cmd := pyjson.Str(c.Get("commande"))
		inv := AgoraInvocations(cmd, 0)
		l := []any{}
		for _, a := range inv {
			m := []any{}
			for _, s := range a {
				m = append(m, s)
			}
			l = append(l, m)
		}
		if got, py := pyjson.Dumps(l, -1), pyjson.Dumps(c.Get("invocations"), -1); got != py {
			t.Errorf("invocations %q\n go : %s\n py : %s", cmd, got, py)
		}
		data := map[string]any{"agent_id": "a1", "tool_name": "Bash", "tool_input": map[string]any{"command": cmd}}
		if pyjson.Truthy(c.Get("sans_agent")) {
			delete(data, "agent_id")
		}
		expected := ""
		if c.Get("refus") != nil {
			expected = pyjson.Str(c.Get("refus"))
		}
		if got := SubagentRefusal(data, written); got != expected {
			t.Errorf("refus %q\n go : %q\n py : %q", cmd, got, expected)
		}
	}
}
