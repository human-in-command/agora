package connector

// agora/session.terminate outside spawn, by the connector. No claude: a
// throwaway registry (temporary HOME) and, for the real operation, a `sleep`
// started by the trial, killed by it.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
)

func claudeConnector(t *testing.T, o contract.Tool) *Connector {
	return &Connector{Conf: pyjson.New(), Machine: machine.LocalePath(), Tools: []contract.Tool{o},
		Journal: func(string) {},
		states:  map[string]string{o.Name(): "confirme"},
		installations: map[string]*contract.Installation{o.Name(): {Tool: o.Name(), Binary: "/nulle/part/claude",
			Version: claude.MessagingVersion}},
		repos: map[string]repos{}}
}

func endAction(par string, key, pid, cwd any) *pyjson.Object {
	return servedAction(pyjson.O("id", "7", "type", CapTerminate, "parametres", pyjson.O("mode", ModeOutsideLaunch,
		"par", par, "outil", claude.Tool, "session_id", int64(42), "code", "abcde",
		"session_key", key, "pid", pid, "cwd", cwd)))
}

func throwawayClaude(t *testing.T) (*claude.Claude, string) {
	if !machine.ShutdownSupported() {
		t.Skip("arrêt non porté sur ce système")
	}
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	root := filepath.Join(d, "cc")
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	return claude.New(machine.LocalePath(), pyjson.O("claude_dir", root), nil), root
}

// The installation declaration carries `modes` in the existing
// agora/session.terminate entry — not one more capability.
func TestDeclarationModes(t *testing.T) {
	cl, _ := throwawayClaude(t)
	c := claudeConnector(t, cl)
	states := c.InstallationCapabilities(claude.Tool)
	yes, ok := states[CapTerminate].(contract.Yes)
	if !ok || strings.Join(yes.Modes, ",") != "cle,pid" {
		t.Fatalf("%#v", states[CapTerminate])
	}
	if len(states) != 13 {
		t.Errorf("%d installation capabilities, 13 expected (5 installation including host.models.list + 8 static session)", len(states))
	}
	p, _ := ToOrderedDeclaration(states)
	if got := pyjson.Dumps(pyjson.Obj(p.Get(CapTerminate)).Get("modes"), -1); got != `["cle", "pid"]` {
		t.Errorf("modes déclarés : %s", got)
	}
	if pyjson.Obj(p.Get("agora/host.session.spawn")).Has("modes") {
		t.Error("modes sur une autre capacité")
	}
}

// modelessTool: terminates what it spawns, declares no mode.
type modelessTool struct{ *claude.Claude }

func (modelessTool) Modes(string, any) []string { return nil }

// Proof by the negative: without the declared mode, refusal before the tool.
func TestEndOutsideLaunchWithoutModeRefused(t *testing.T) {
	cl, _ := throwawayClaude(t)
	c := claudeConnector(t, modelessTool{cl})
	res, err := c.Run(endAction("cle", "k", nil, nil))
	if err != nil || res.Get("status") != "rejected" || !strings.Contains(pyjson.Str(res.Get("detail")), "sub-capability not declared") {
		t.Fatalf("%s %v", pyjson.Dumps(res, -1), err)
	}
	c = claudeConnector(t, cl)
	res, _ = c.Run(endAction("nimporte", "k", nil, nil))
	if res.Get("status") != "rejected" {
		t.Fatalf("par inconnu : %s", pyjson.Dumps(res, -1))
	}
	// session unknown to the machine
	res, _ = c.Run(endAction("cle", "44444444-dddd-4ddd-8ddd-444444444444", nil, nil))
	if res.Get("status") != "rejected" || !strings.Contains(pyjson.Str(res.Get("detail")), "session unknown") {
		t.Fatalf("inconnue : %s", pyjson.Dumps(res, -1))
	}
}
