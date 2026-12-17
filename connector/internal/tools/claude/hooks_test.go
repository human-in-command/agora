package claude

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

// A settings.json with other hooks (another startup hook, another matcher) and
// other settings, and an old hook shim hook to set again (moved from
// `installation`).
const settingsSentinel = `{
  "cleanupPeriodDays": 7,
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "/home/alice/.odea/bin/odea cale claude demarrer", "async": true}]},
      {"hooks": [{"type": "command", "command": "/home/alice/demo-ops/services/host-mcp/hook-demarrage"}]}
    ],
    "PreCompact": [
      {"hooks": [{"type": "command", "command": "/home/alice/.odea/bin/odea shim claude pause"}]}
    ],
    "PreToolUse": [
      {"matcher": "Edit", "hooks": [{"type": "command", "command": "autre-outil"}]}
    ]
  },
  "model": "opus"
}`

func TestClaudeMergeRoundTrip(t *testing.T) {
	r := load(t, settingsSentinel)
	f := ClaudeFile("/x")
	ev, _ := f.Events(r, true)
	if err := hooks.Merge(ev, ClaudeHooks(bin), claudeEntry); err != nil {
		t.Fatal(err)
	}
	ss := pyjson.List(ev.Get("SessionStart"))
	first := pyjson.Obj(pyjson.List(pyjson.Obj(ss[0]).Get("hooks"))[0])
	if first.Get("command") != bin+" shim claude start" || first.Get("async") != true || len(ss) != 2 {
		t.Fatalf("SessionStart : la cale à sa place, ses réglages et l'autre hook gardés : %s", pyjson.Dumps(ss, -1))
	}
	ptu := pyjson.List(ev.Get("PreToolUse"))
	h := pyjson.Obj(pyjson.List(pyjson.Obj(ptu[1]).Get("hooks"))[0])
	if pyjson.Obj(ptu[1]).Get("matcher") != "Bash" || h.Get("command") != bin+" shim claude pre-tool" || pyjson.Str(h.Get("timeout")) != "10" {
		t.Fatalf("PreToolUse : %s", pyjson.Dumps(ptu, -1))
	}
	if r.Keys()[0] != "cleanupPeriodDays" || r.Get("model") != "opus" || len(ptu) != 2 {
		t.Fatal("les autres réglages doivent rester tels quels")
	}
	// The former PreCompact hook goes away.
	if ev.Get("PreCompact") != nil {
		t.Fatalf("PreCompact : %s", pyjson.Dumps(ev, -1))
	}
	// Idempotent: a second pass changes nothing.
	after := pyjson.Dumps(r, 2)
	if err := hooks.Merge(ev, ClaudeHooks(bin), claudeEntry); err != nil || pyjson.Dumps(r, 2) != after {
		t.Fatal("seconde passe : rien ne doit changer")
	}
	// Removal: only our hooks go, the others stay.
	if err := hooks.Merge(ev, nil, claudeEntry); err != nil {
		t.Fatal(err)
	}
	if d := pyjson.Dumps(r, 2); strings.Contains(d, "cale claude") || !strings.Contains(d, "hook-demarrage") || !strings.Contains(d, "autre-outil") {
		t.Fatalf("retrait : %s", d)
	}
}
