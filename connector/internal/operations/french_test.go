package operations

import (
	"path/filepath"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/state"
)

// The service counts the French words the command says it was called with.
func TestServiceCountsFrenchWords(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "french_aliases.json")
	sv := &Service{Machine: fakeMachine{}, Grammar: g, FrenchUse: file,
		API: func(string, string, any, int64) (any, error) { return nil, errTest("any") }}
	sv.Handle(map[string]any{"v": int64(g.Protocol), "command": "whoami", "args": map[string]any{},
		"french": []any{"moi", int64(3)}}, 0, false)
	u := state.ReadFrenchUse(file)
	if u.Total != 1 || u.Words["moi"] != 1 {
		t.Errorf("%+v", u)
	}
}
