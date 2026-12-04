package hooks

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

const bin = "/home/l/.agora/bin/agora"

func load(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func testEntry(h Hook) *pyjson.Object {
	o := pyjson.O("type", "command", "command", h.Command)
	if h.Timeout > 0 {
		o.Set("timeout", h.Timeout)
	}
	return o
}

// A settings.json with other hooks (another startup hook, another matcher)
// and other settings, and an old hook of the hook shim to be put back (it
// tests the generic mechanics of Merge, independent of the tool).
const testSettings = `{
  "cleanupPeriodDays": 7,
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "/home/l/.agora/bin/agora cale claude demarrer", "async": true}]},
      {"hooks": [{"type": "command", "command": "/home/l/sentinel-control/services/sentinel-mcp/hook-demarrage"}]}
    ],
    "PreToolUse": [
      {"matcher": "Edit", "hooks": [{"type": "command", "command": "autre-outil"}]}
    ]
  },
  "model": "opus"
}`

func TestMergeRoundTrip(t *testing.T) {
	r := load(t, testSettings)
	f := ToolFile{Name: "essai", Path: "/x", Factory: testEntry,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) { return SubObject(r, "hooks", create, nil) }}
	ev, _ := f.Events(r, true)
	wanted := []Hook{
		{Event: "SessionStart", Command: bin + " cale claude demarrer"},
		{Event: "PreToolUse", Matcher: "Bash", Command: bin + " cale claude avant-outil", Timeout: 10},
	}
	if err := Merge(ev, wanted, testEntry); err != nil {
		t.Fatal(err)
	}
	ss := pyjson.List(ev.Get("SessionStart"))
	first := pyjson.Obj(pyjson.List(pyjson.Obj(ss[0]).Get("hooks"))[0])
	if first.Get("command") != bin+" cale claude demarrer" || first.Get("async") != true || len(ss) != 2 {
		t.Fatalf("SessionStart : la cale à sa place, ses réglages et l'autre hook gardés : %s", pyjson.Dumps(ss, -1))
	}
	ptu := pyjson.List(ev.Get("PreToolUse"))
	h := pyjson.Obj(pyjson.List(pyjson.Obj(ptu[1]).Get("hooks"))[0])
	if pyjson.Obj(ptu[1]).Get("matcher") != "Bash" || h.Get("command") != bin+" cale claude avant-outil" || pyjson.Str(h.Get("timeout")) != "10" {
		t.Fatalf("PreToolUse : %s", pyjson.Dumps(ptu, -1))
	}
	if r.Keys()[0] != "cleanupPeriodDays" || r.Get("model") != "opus" || len(ptu) != 2 {
		t.Fatal("les autres réglages doivent rester tels quels")
	}
	// Idempotent: a second pass changes nothing.
	after := pyjson.Dumps(r, 2)
	if err := Merge(ev, wanted, testEntry); err != nil || pyjson.Dumps(r, 2) != after {
		t.Fatal("seconde passe : rien ne doit changer")
	}
	// Removal: only our hooks leave, the others stay.
	if err := Merge(ev, nil, testEntry); err != nil {
		t.Fatal(err)
	}
	if d := pyjson.Dumps(r, 2); strings.Contains(d, "cale claude") || !strings.Contains(d, "hook-demarrage") || !strings.Contains(d, "autre-outil") {
		t.Fatalf("retrait : %s", d)
	}
}

func TestQuoteAndRecognize(t *testing.T) {
	if Quote("/a b/.agora/bin/agora") != "'/a b/.agora/bin/agora'" || Quote(bin) != bin {
		t.Fatal("citation")
	}
	for _, c := range []string{bin + " cale claude pause", "'/a b/.agora/bin/agora' cale zcode invite"} {
		if !IsOurs(c) {
			t.Fatalf("non reconnu : %s", c)
		}
	}
	if IsOurs("/usr/bin/agora cale claude pause") {
		t.Fatal("reconnaissance")
	}
}
