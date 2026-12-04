package connector

// No more spawn mode. The `mode` parameter of an old server is ignored
// (never passed on to the tool), and said in the log.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func TestPositiveInt(t *testing.T) {
	for v, want := range map[any]int64{nil: 0, int64(7): 7, 0: 0, -3: 0, true: 0, "x": 0} {
		if got := positiveInt(v); got != want {
			t.Errorf("%v : %d", v, got)
		}
	}
}

func TestIgnoredMode(t *testing.T) {
	for _, c := range []struct {
		mode any
		want string
	}{
		{nil, ""},
		{"", ""},
		{"  ", ""},
		{" ask ", `"ask"`},
		{"plan", `"plan"`},
		{3, "unreadable"},
	} {
		if got := ignoredMode(pyjson.O("mode", c.mode)); got != c.want {
			t.Errorf("%v : %q, attendu %q", c.mode, got, c.want)
		}
	}
	if got := ignoredMode(pyjson.New()); got != "" {
		t.Errorf("absent : %q", got)
	}
}

// launcherTool: a tool that spawns, and keeps what it was asked.
type launcherTool struct{ received *contract.Launch }

func (*launcherTool) Name() string                                        { return "cursor-agent" }
func (*launcherTool) ShortName() string                                   { return "cursor" }
func (*launcherTool) Label() string                                       { return "Cursor Agent" }
func (*launcherTool) DetectInstallation() (*contract.Installation, error) { return nil, nil }
func (*launcherTool) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, &contract.No{Reason: "aucune"}
}
func (*launcherTool) Version(*contract.LocalSession) string         { return "" }
func (*launcherTool) LaunchCondition(*contract.Installation) string { return "" }
func (o *launcherTool) Launch(l contract.Launch) (*contract.LaunchedSession, error) {
	o.received = &l
	return &contract.LaunchedSession{Job: "j1", SessionKey: "j1"}, nil
}

// A spawn from an old server that carries `mode: "ask"` leaves anyway,
// without mode (the field no longer exists), and the log says so.
func TestLaunchWithModeIgnoredAndLogged(t *testing.T) {
	root := machine.RealPath(t.TempDir())
	folder := filepath.Join(root, "ws")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	o := &launcherTool{}
	var journal []string
	c := &Connector{Conf: pyjson.New(), Machine: machine.LocalePath(), Tools: []contract.Tool{o},
		Journal:       func(l string) { journal = append(journal, l) },
		states:        map[string]string{o.Name(): "confirme"},
		installations: map[string]*contract.Installation{o.Name(): {Binary: "/nulle/part/cursor-agent"}},
		repos:         map[string]repos{},
		rules:         &contract.Rules{Roots: []string{root}}}
	res, err := c.Run(servedAction(pyjson.O("id", "12", "type", CapLaunch, "parametres", pyjson.O("outil", o.Name(),
		"dossier", folder, "nom", "n", "consigne", "Accueil", "mode", "ask", "fil", 474, "brief_msg", 21500))))
	if err != nil || res.Get("status") != "done" || o.received == nil {
		t.Fatalf("lancement : %v %v", pyjson.Dumps(res, -1), err)
	}
	// the thread and the message of the brief, for the pointer of a cut
	// brief.
	if o.received.Thread != 474 || o.received.BriefMsg != 21500 {
		t.Fatalf("fil %d, brief_msg %d", o.received.Thread, o.received.BriefMsg)
	}
	if !slices.ContainsFunc(journal, func(l string) bool {
		return strings.Contains(l, "action 12") && strings.Contains(l, `mode "ask" ignored`)
	}) {
		t.Fatalf("journal %q", journal)
	}
}
