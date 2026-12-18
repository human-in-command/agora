package delivery

// The witnesses produced once by the Python (`agora_livraison.py`), with a
// fake API (testdata/temoins_python.json): the dropped text, the welcome of
// a Claude Code session (response returned to the hook shim and calls to
// Odea), byte for byte. The texts are now this binary's own (they went
// English, the Python reference is gone): `ODEA_WRITE_WITNESSES=1 go test
// ./internal/delivery` rewrites the expected texts (message format, outage
// notice, welcome responses) with what the service answers — to read in the
// diff before committing. System lines carry "Pas de réponse attendue.", and
// the "Réveil" line of the welcome its simple words (then the permissions) —
// witnesses updated, the rest as the Python returned it.

import (
	"agora/connector/internal/v3fake"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func witnesses(t *testing.T) *pyjson.Object {
	t.Helper()
	b, err := os.ReadFile("testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func TestFormatWitnesses(t *testing.T) {
	tm := witnesses(t)
	rewriting := os.Getenv("ODEA_WRITE_WITNESSES") == "1"
	n := 0
	for _, x := range pyjson.List(tm.Get("formats")) {
		c := pyjson.Obj(x)
		m, err := Normalize(wireItem(pyjson.Obj(c.Get("item"))))
		if err != nil {
			t.Fatalf("normaliser %s : %v", pyjson.Dumps(c.Get("item"), -1), err)
		}
		expected := c.Get("texte")
		if expected == nil {
			t.Errorf("témoin sans texte : %s", pyjson.Dumps(c.Get("item"), -1))
			continue
		}
		got := Format(m, pyjson.Truthy(c.Get("sujet")), pyjson.Truthy(c.Get("pied")), pyjson.Str(c.Get("acces")))
		if rewriting {
			c.Set("texte", got)
		} else if got != expected {
			t.Errorf("format %s (subject %v, footer %v, %s)\n go: %q\n py: %q", pyjson.Dumps(c.Get("item"), -1),
				c.Get("sujet"), c.Get("pied"), c.Get("acces"), got, expected)
		}
		n++
	}
	if n < 100 {
		t.Errorf("only %d witnesses", n)
	}
	if rewriting {
		if err := os.WriteFile("testdata/temoins_python.json", []byte(pyjson.Dumps(tm, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOutageAndCursorWitnesses(t *testing.T) {
	tm := witnesses(t)
	rewriting := os.Getenv("ODEA_WRITE_WITNESSES") == "1"
	for _, x := range pyjson.List(tm.Get("pannes")) {
		c := pyjson.Obj(x)
		d, _ := pyjson.Number(c.Get("duree"))
		got := AnnounceOutage(pyjson.Str(c.Get("kind")), pyjson.Str(c.Get("detail")), d)
		if rewriting {
			c.Set("texte", got)
		} else if got != c.Get("texte") {
			t.Errorf("outage %v: %q", d, got)
		}
	}
	if rewriting {
		if err := os.WriteFile("testdata/temoins_python.json", []byte(pyjson.Dumps(tm, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range pyjson.List(tm.Get("curseurs")) {
		c := pyjson.Obj(x)
		s := func(v any) string {
			if v == nil {
				return ""
			}
			return pyjson.Str(v)
		}
		if got := Further(s(c.Get("a")), s(c.Get("b"))); got != s(c.Get("r")) {
			t.Errorf("plus_loin(%v, %v) = %q, py %v", c.Get("a"), c.Get("b"), got, c.Get("r"))
		}
	}
}

// fakeMachine: the ancestry of the hook shim (999 → 4242 → …).
type fakeMachine struct {
	contract.Machine
	parents map[int]int
}

func (f fakeMachine) Name() string { return "linux" }
func (f fakeMachine) System() contract.System {
	fake := false
	return contract.System{OS: "linux", Kernel: "6.8.0", Arch: "x86_64", WSL: &fake, Version: "Ubuntu 24.04"}
}
func (f fakeMachine) Parent(pid int) (int, error) {
	if p, ok := f.parents[pid]; ok {
		return p, nil
	}
	return 0, errors.New("inconnu")
}
func (f fakeMachine) CommandLine(int) ([]string, error)        { return nil, errors.New("non") }
func (f fakeMachine) ProcessAlive(int, string) (bool, error)   { return true, nil }
func (f fakeMachine) ListenLocal(string) (net.Listener, error) { return nil, errors.New("non") }

type recordedCall struct {
	method, path string
	body         any
	session      int64
}

func fakeCall(scenario string, journal *[]recordedCall) Call {
	return func(m, ch string, body any, _ time.Duration, session int64) (any, error) {
		*journal = append(*journal, recordedCall{m, ch, body, session})
		switch {
		case m == "POST" && ch == "/v2/sessions":
			switch scenario {
			case "injoignable":
				return nil, &api.Unreachable{Reason: "URLError : connect: connection refused"}
			case "refus":
				return nil, api.NewRefusal(403, map[string]any{"error": "repo_inconnu", "why": "dépôt inconnu", "what_to_do": "le déclarer"})
			}
			var role any = "pilote"
			if scenario == "sans_code" {
				role = nil
			}
			r := pyjson.O("session_id", 61, "code", "dalor", "role", role, "identity", pyjson.O("machine", "host",
				"repo", "demo-ops", "agent_type", "claude-code", "handle", "demo-ops-claude",
				"name", "demo-ops-claude"), "wake_mode", "poussee")
			if scenario == "sans_code" {
				r.Del("code")
			}
			return r, nil
		case m == "GET":
			switch scenario {
			case "fiche_refusee":
				return nil, api.NewRefusal(404, map[string]any{"error": "inconnue", "why": "session close"})
			case "fiche_injoignable":
				return nil, &api.Unreachable{Reason: "TimeoutError : timed out"}
			}
			return pyjson.O("text", "FICHE complète\nligne 2\n"), nil
		}
		return nil, errors.New("appel inattendu " + ch)
	}
}

func toGo(v any) any {
	o := pyjson.Obj(v)
	if o == nil {
		return v
	}
	m := map[string]any{}
	for _, k := range o.Keys() {
		m[k] = o.Get(k)
	}
	return m
}

// addClaudeFields reproduces `tools/claude.(*Claude).AddFields`
// (contract.DeclarationFields): pid and system, moved out of this package —
// `delivery` cannot import `tools/claude` (which imports `delivery`, for
// Unsubscribed etc.), so this witness stays here, identical, so that
// TestWelcomeWitnesses keeps covering DeclarationBody.
func addClaudeFields(sig contract.Signal) contract.ToolFields {
	rawShell := sig.Shell
	shell := filepath.Base(strings.ReplaceAll(rawShell, `\`, "/"))
	if rawShell == "" {
		shell = ""
	}
	if strings.HasSuffix(strings.ToLower(shell), ".exe") {
		shell = shell[:len(shell)-4]
	}
	if shell != "" {
		if r := []rune(shell); len(r) > 40 {
			shell = string(r[:40])
		}
	}
	return contract.ToolFields{PID: sig.PID, Shell: shell}
}

func TestWelcomeWitnesses(t *testing.T) {
	tm := witnesses(t)
	rewriting := os.Getenv("ODEA_WRITE_WITNESSES") == "1"
	for _, x := range pyjson.List(tm.Get("accueils")) {
		c := pyjson.Obj(x)
		scenario := pyjson.Str(c.Get("scenario"))
		if scenario == "sans_depot" {
			// the Python declared such a session as "aucun"; a folder outside any
			// project is no longer declared (TestWelcomeOutsideProjectIsNotDeclared).
			continue
		}
		parents := map[int]int{999: 4242}
		if scenario == "hors_ascendance" {
			parents = map[int]int{999: 1}
		}
		var journal []recordedCall
		a := NewWelcome(v3fake.TimedCall(t, fakeCall(scenario, &journal)), fakeMachine{parents: parents}, nil)
		a.Tools = []contract.Tool{&fakeTool{name: "claude-code", label: "Claude Code", fields: addClaudeFields}}
		a.Root = func(cwd string) string {
			if cwd == "/tmp/nulle-part" {
				return ""
			}
			return "/home/alice/demo-ops"
		}
		if scenario == "exclu" {
			a.ToolState = func(string) string { return "exclu" }
		}
		sig := toGo(c.Get("signal"))
		r := a.Start(sig, 999, true)
		py := pyjson.Dumps(c.Get("reponse"), -1)
		if rewriting {
			// the tree of the answer, in the order it is written
			loaded, err := pyjson.Load([]byte(pyjson.Dumps(r, -1)))
			if err != nil {
				t.Fatal(err)
			}
			c.Set("reponse", loaded)
		} else if got := pyjson.Dumps(r, -1); got != py {
			t.Errorf("%s %s:\n go: %s\n py: %s", scenario, c.Get("geste"), got, py)
		}
		calls := pyjson.List(c.Get("appels"))
		if len(calls) != len(journal) {
			t.Errorf("%s %s : %d appels, py %d", scenario, c.Get("geste"), len(journal), len(calls))
			continue
		}
		for i, ap := range calls {
			p := pyjson.Obj(ap)
			g := journal[i]
			var sess any
			if g.session != 0 {
				sess = g.session
			}
			got := pyjson.Dumps(pyjson.O("methode", g.method, "chemin", g.path, "corps", g.body, "session", sess), -1)
			if py := pyjson.Dumps(p, -1); got != py {
				t.Errorf("%s %s call %d:\n go: %s\n py: %s", scenario, c.Get("geste"), i, got, py)
			}
		}
	}
	if rewriting {
		if err := os.WriteFile("testdata/temoins_python.json", []byte(pyjson.Dumps(tm, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A folder in no project (no git root, no approved folder) is never declared:
// the session is refused with a reason and the connector makes no call to Odea.
func TestWelcomeOutsideProjectIsNotDeclared(t *testing.T) {
	var journal []recordedCall
	a := NewWelcome(v3fake.TimedCall(t, fakeCall("sans_depot", &journal)), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{&fakeTool{name: "claude-code", label: "Claude Code", fields: addClaudeFields}}
	a.Root = func(string) string { return "" }
	sig := map[string]any{"outil": "claude-code", "cle": "8b0c-1", "pid": 4242, "cwd": "/tmp/nulle-part",
		"mode": "bypassPermissions", "source": "startup", "socket": "/tmp/s.sock", "jeton": "j", "shell": "/bin/bash"}
	r := a.Start(sig, 999, true)
	o := pyjson.Obj(r)
	if o == nil || o.Get("served") != false || pyjson.Str(o.Get("refusal")) != "outside_project" {
		t.Fatalf("got %s", pyjson.Dumps(r, -1))
	}
	if len(journal) != 0 {
		t.Fatalf("no call expected, got %d", len(journal))
	}
}
