package cursor

import "testing"

// The context estimate, on two measured turns (turn 1 without a tool; turn 2
// with a file read = two calls, prefix read twice from cache).
func TestContextAfterTurn(t *testing.T) {
	t1 := cursorTokens{Input: 4, Output: 4, CacheRead: 8033, CacheWrite: 8715}
	t2 := cursorTokens{Input: 6, Output: 83, CacheRead: 33667, CacheWrite: 260}
	c1 := ContextAfterTurn(0, t1)
	if c1 != 16756 {
		t.Fatalf("premier tour : %d, attendu 16756", c1)
	}
	// The cache read of turn 2 (33,667, two calls) does NOT count: only what
	// entered the context is added.
	if c2 := ContextAfterTurn(c1, t2); c2 != 16756+6+260+83 {
		t.Fatalf("tour suivant : %d", c2)
	}
	if c := ContextAfterTurn(c1, cursorTokens{}); c != c1 {
		t.Fatalf("tour sans usage : %d", c)
	}
}

func TestResultUsage(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   cursorTokens
		ok     bool
	}{
		{"camelCase (CLI actuelle)",
			`{"type":"system"}` + "\n" + `{"type":"result","subtype":"success","usage":{"inputTokens":120,"outputTokens":30,"cacheReadTokens":4000,"cacheWriteTokens":500}}`,
			cursorTokens{Input: 120, Output: 30, CacheRead: 4000, CacheWrite: 500, Turns: 1}, true},
		{"snake_case (version plus ancienne)",
			`{"type":"result","subtype":"success","usage":{"input_tokens":12,"output_tokens":3}}`,
			cursorTokens{Input: 12, Output: 3, Turns: 1}, true},
		{"résultat sans usage", `{"type":"result","subtype":"success","result":"ok"}`, cursorTokens{}, false},
		{"usage vide", `{"type":"result","usage":{}}`, cursorTokens{}, false},
		{"pas un résultat", `{"type":"assistant","usage":{"inputTokens":5}}`, cursorTokens{}, false},
		{"sortie vide", "", cursorTokens{}, false},
	}
	for _, c := range cases {
		got, ok := ResultUsage(c.output)
		if got != c.want || ok != c.ok {
			t.Errorf("%s : %+v %v, attendu %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
