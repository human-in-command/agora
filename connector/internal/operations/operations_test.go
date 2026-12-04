package operations

import (
	"agora/connector/internal/v3fake"
	"bytes"
	"encoding/json"
	"net"
	"os"
	"sort"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

// The witnesses: the Python's `ServeurLocal.traiter`, produced once, with a
// scripted fake API (testdata/temoins_python.json). Each case is replayed:
// same calls to Agora (method, path, body, session), same response, byte for
// byte. The texts of the responses are now this binary's own (they went
// English, the Python reference is gone): `AGORA_WRITE_WITNESSES=1 go test
// ./internal/operations` rewrites the expected response of each case with
// what the service answers — to read in the diff before committing. The calls
// to Agora stay compared.

type fakeMachine struct{ parents map[int]int }

func (fakeMachine) Name() string                             { return "faux" }
func (fakeMachine) System() contract.System                  { return contract.System{OS: "linux"} }
func (fakeMachine) ProcessAlive(int, string) (bool, error)   { return true, nil }
func (fakeMachine) ProcessStart(int) (string, error)         { return "1", nil }
func (fakeMachine) CommandLine(int) ([]string, error)        { return nil, nil }
func (fakeMachine) Lock(string) (contract.Lock, error)       { return nil, nil }
func (fakeMachine) ListenLocal(string) (net.Listener, error) { return nil, nil }
func (fakeMachine) Peer(net.Conn) (int, int, error)          { return 0, 0, nil }
func (fakeMachine) Service() contract.Service                { return nil }
func (fakeMachine) PointerPath() contract.Pointer            { return nil }
func (fakeMachine) LogHint() string                          { return "" }

// Capabilities: not exercised by these witnesses, neutral values are enough
// to satisfy contrat.Machine.
func (fakeMachine) ACLProtection() bool            { return false }
func (fakeMachine) GraphicalDisplay() bool         { return true }
func (fakeMachine) ReliableHomeVariable() bool     { return true }
func (fakeMachine) SystemErrorName(uintptr) string { return "" }
func (fakeMachine) DetachedLaunchProven() bool     { return false }

func (m fakeMachine) Parent(pid int) (int, error) {
	p, ok := m.parents[pid]
	if !ok {
		return 0, os.ErrNotExist
	}
	return p, nil
}

type fakeTool struct{}

func (fakeTool) Name() string                                        { return "claude-code" }
func (fakeTool) ShortName() string                                   { return "claude" }
func (fakeTool) Label() string                                       { return "Claude Code" }
func (fakeTool) DetectInstallation() (*contract.Installation, error) { return nil, nil }
func (fakeTool) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, nil
}
func (fakeTool) Version(*contract.LocalSession) string { return "" }
func (fakeTool) ProcessSessions() map[int]string {
	return map[int]string{1000: "cle-61", 3000: "cle-off"}
}

func toMap(t *testing.T, v any) any {
	var out any
	d := json.NewDecoder(bytes.NewReader([]byte(pyjson.Dumps(v, -1))))
	d.UseNumber()
	if err := d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPythonWitnesses(t *testing.T) {
	b, err := os.ReadFile("testdata/temoins_python.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := pyjson.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	root := pyjson.Obj(v)
	fixed, _ := time.Parse(time.RFC3339, root.Get("fixe").(string))
	Now = func() time.Time { return fixed }
	defer func() { Now = time.Now }()
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sessions := root.Get("sessions")
	cases := pyjson.List(root.Get("cas"))
	rewriting := os.Getenv("AGORA_WRITE_WITNESSES") == "1"
	if len(cases) < 90 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, x := range cases {
		c := pyjson.Obj(x)
		name := c.Get("nom").(string)
		t.Run(name, func(t *testing.T) {
			script := pyjson.List(c.Get("script"))
			calls := []any{}
			wrongOne := v3fake.SessionCall(t, func(method, path string, body any, session int64) (any, error) {
				if path == "/v2/poste/sessions" {
					return pyjson.O("sessions", sessions), nil
				}
				var s any
				if session != 0 {
					s = session
				}
				calls = append(calls, []any{method, path, body, s})
				if len(script) == 0 {
					return pyjson.New(), nil
				}
				r := pyjson.Obj(script[0])
				script = script[1:]
				switch {
				case r.Has("refus"):
					l := pyjson.List(r.Get("refus"))
					code, _ := pyjson.Int(l[0])
					var body map[string]any
					if o := pyjson.Obj(l[1]); o != nil {
						body, _ = toMap(t, o).(map[string]any)
					}
					e := api.NewRefusal(int(code), body)
					if o := pyjson.Obj(l[1]); o != nil {
						e.PyBody = o
					}
					return nil, e
				case r.Has("injoignable"):
					return nil, &api.Unreachable{Reason: r.Get("injoignable").(string)}
				}
				return r.Get("ok"), nil
			})
			sv := &Service{API: wrongOne, Machine: fakeMachine{map[int]int{4242: 1000, 1000: 1, 3333: 3000, 3000: 1}},
				Tools: []contract.Tool{fakeTool{}}, Grammar: g}
			if e, ok := c.Get("etat_outil").(string); ok {
				sv.ToolState = func(string) string { return e }
			}
			pid, _ := pyjson.Int(c.Get("pid"))
			rep := sv.Handle(toMap(t, c.Get("requete")), int(pid), true)
			if rewriting {
				// the tree of the answer, in the order it is written
				loaded, err := pyjson.Load([]byte(pyjson.Dumps(rep, -1)))
				if err != nil {
					t.Fatal(err)
				}
				c.Set("reponse", loaded)
			} else if got, want := pyjson.Dumps(rep, -1), pyjson.Dumps(c.Get("reponse"), -1); got != want {
				t.Errorf("response\n go: %s\n py: %s", got, want)
			}
			if got, want := pyjson.Dumps(calls, -1), pyjson.Dumps(c.Get("appels"), -1); got != want {
				t.Errorf("calls\n go: %s\n py: %s", got, want)
			}
		})
	}
	if rewriting {
		if err := os.WriteFile("testdata/temoins_python.json", []byte(pyjson.Dumps(root, 1)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Each command of the grammar has its operation, and vice versa (`aide` is
// served without a session).
func TestGrammarOperationsAgreement(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	views := map[string]bool{}
	for _, c := range g.Commands {
		views[c.Name] = true
		if c.Name == "help" {
			continue
		}
		if Table[grammar.ResolveName(c.Name)] == nil {
			t.Errorf("%s : pas de geste", c.Name)
		}
	}
	for _, n := range names() {
		if !views[n] {
			t.Errorf("geste %s : absent de la grammaire", n)
		}
	}
}

// names: the commands that have an operation, sorted (the agreement test).
func names() []string {
	var out []string
	for k := range Table {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The ping says the version of the binary in "version" (semver),
// "connecteur" remains the version of the local socket ("1"); without
// BinaryVersion, the response of the Python witness.
func TestPingBinaryVersion(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	sv := &Service{Machine: fakeMachine{}, Grammar: g, BinaryVersion: "0.1.40"}
	rep := sv.Handle(map[string]any{"v": int64(g.Protocol), "command": "ping"}, 4242, true)
	if pyjson.Str(rep.Get("version")) != "0.1.40" || pyjson.Str(rep.Get("connector")) != "1" || pyjson.Str(rep.Get("output")) != "pong" {
		t.Fatalf("%s", pyjson.Dumps(rep, -1))
	}
	sv.BinaryVersion = ""
	if rep := sv.Handle(map[string]any{"v": int64(g.Protocol), "command": "ping"}, 4242, true); rep.Has("version") {
		t.Fatalf("sans version : %s", pyjson.Dumps(rep, -1))
	}
}
