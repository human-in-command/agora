package connector

// Remote Control is no longer the default of a spawn; the machine has to ask
// for it (`remote_control` true in its configuration).

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func TestLaunchRemoteControlOnlyIfMachineAsks(t *testing.T) {
	root := machine.RealPath(t.TempDir())
	folder := filepath.Join(root, "ws")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		conf *pyjson.Object
		want bool
	}{
		{"défaut", pyjson.New(), false},
		{"explicite faux", pyjson.O("outils", pyjson.O("cursor-agent", pyjson.O("remote_control", false))), false},
		{"explicite vrai", pyjson.O("outils", pyjson.O("cursor-agent", pyjson.O("remote_control", true))), true},
	} {
		o := &launcherTool{}
		cn := &Connector{Conf: c.conf, Machine: machine.LocalePath(), Tools: []contract.Tool{o},
			Journal:       func(string) {},
			states:        map[string]string{o.Name(): "confirme"},
			installations: map[string]*contract.Installation{o.Name(): {Binary: "/nulle/part/cursor-agent"}},
			repos:         map[string]repos{},
			rules:         &contract.Rules{Roots: []string{root}}}
		res, err := cn.Run(servedAction(pyjson.O("id", "13", "type", CapLaunch, "parametres", pyjson.O("outil", o.Name(),
			"dossier", folder, "nom", "n", "consigne", "Accueil"))))
		if err != nil || res.Get("status") != "done" || o.received == nil {
			t.Fatalf("%s : lancement : %v %v", c.name, pyjson.Dumps(res, -1), err)
		}
		if o.received.RemoteControl != c.want {
			t.Errorf("%s : RemoteControl %v, attendu %v", c.name, o.received.RemoteControl, c.want)
		}
	}
}
