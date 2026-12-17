package zcode

import (
	"strings"
	"testing"

	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
)

const bin = "/home/alice/.odea/bin/odea"

func load(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

const zcodeSentinel = `{
  "model": "glm",
  "hooks": {
    "enabled": true,
    "events": {
      "Stop": [{"hooks": [{"type": "command", "command": "autre-hook", "enabled": true}]}]
    }
  }
}`

// sameSettings: same settings, same groups in each event (the order of event KEYS
// means nothing to the tool: an event emptied then put back comes back last).
func sameSettings(t *testing.T, a, b *pyjson.Object) {
	t.Helper()
	ea, eb := pyjson.Obj(a.Get("hooks")), pyjson.Obj(b.Get("hooks"))
	if ea.Len() != eb.Len() {
		t.Fatalf("événements : %v / %v", ea.Keys(), eb.Keys())
	}
	for _, k := range eb.Keys() {
		if pyjson.Dumps(ea.Get(k), -1) != pyjson.Dumps(eb.Get(k), -1) {
			t.Fatalf("%s : %s\n≠ %s", k, pyjson.Dumps(ea.Get(k), -1), pyjson.Dumps(eb.Get(k), -1))
		}
	}
	for _, k := range b.Keys() {
		if k != "hooks" && pyjson.Dumps(a.Get(k), -1) != pyjson.Dumps(b.Get(k), -1) {
			t.Fatalf("réglage %s changé", k)
		}
	}
}

func TestZCodeMergeUnchecked(t *testing.T) {
	r := load(t, zcodeSentinel)
	origin := pyjson.Dumps(r, 2)
	f := ZCodeFile("/x")
	ev, _ := f.Events(r, false)
	// ZCode unticked: nothing to install, nothing changed.
	if err := hooks.Merge(ev, nil, zcodeEntry); err != nil || pyjson.Dumps(r, 2) != origin {
		t.Fatalf("décoché : %v %s", err, pyjson.Dumps(r, 2))
	}
	// Ticked: three events, enabled and timeout set; the other hook kept.
	hooks.Merge(ev, ZCodeHooks(bin), zcodeEntry)
	for _, e := range []string{"SessionStart", "UserPromptSubmit"} {
		g := pyjson.List(ev.Get(e))
		if len(g) != 1 || !strings.Contains(pyjson.Dumps(g, -1), `"enabled": true`) {
			t.Fatalf("%s : %s", e, pyjson.Dumps(g, -1))
		}
	}
	if g := pyjson.Dumps(ev.Get("Stop"), -1); !strings.Contains(g, "autre-hook") || !strings.Contains(g, "shim zcode stop") {
		t.Fatalf("Stop : %s", g)
	}
	// Removed: the original.
	hooks.Merge(ev, nil, zcodeEntry)
	sameSettings(t, pyjson.Obj(r.Get("hooks")), pyjson.Obj(load(t, origin).Get("hooks")))
}

func TestMergeCreatesZCodeHooks(t *testing.T) {
	r := load(t, `{"model": "x"}`)
	ev, _ := ZCodeFile("/x").Events(r, true)
	hooks.Merge(ev, ZCodeHooks(bin), zcodeEntry)
	if pyjson.Obj(r.Get("hooks")).Get("enabled") != true || pyjson.Obj(pyjson.Obj(r.Get("hooks")).Get("events")).Len() != 3 {
		t.Fatalf("%s", pyjson.Dumps(r, -1))
	}
}
