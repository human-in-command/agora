package delivery

// A session no hook declares (cursor-agent -p) is declared by the connector
// itself, which spawned it.

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestDeclareLaunched(t *testing.T) {
	a, j := welcomePause(t, &fakeTool{name: "cursor-agent"})
	d, err := a.DeclareLaunched(contract.Signal{Tool: "cursor-agent", Key: "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab",
		Cwd: "/home/alice/sentinel-control", Role: "relecteur", Source: "startup"})
	if err != nil {
		t.Fatal(err)
	}
	if d.SessionID != 61 || d.Code != "dalor" || !strings.Contains(d.Welcome, "FICHE") || d.Served ||
		!strings.Contains(d.Wakeup, "delivery disabled") {
		t.Fatalf("%+v", d)
	}
	// Found in an onboarding trial: the spawned session reads its "Réveil"
	// line too, after the welcome sheet — not only the connector's log.
	if i, k := strings.Index(d.Welcome, "FICHE"), strings.Index(d.Welcome, d.Wakeup); k < 0 || k < i {
		t.Fatalf("Réveil absent de l'accueil, ou avant la fiche :\n%s", d.Welcome)
	}
	if len(*j) != 1 {
		t.Fatalf("%d déclarations", len(*j))
	}
	c := pyjson.Obj((*j)[0][2])
	if c.Get("agent_type") != "cursor-agent" || c.Get("session_key") != "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab" ||
		c.Get("repo") != "sentinel-control" || c.Get("role") != "relecteur" || pyjson.Truthy(c.Get("push_paused")) {
		t.Fatalf("corps %s", pyjson.Dumps(c, -1))
	}
	if c.Has("action") {
		t.Fatalf("action sans lancement : %s", pyjson.Dumps(c, -1))
	}
}

// The number of the spawn action leaves in the declaration — Agora attaches
// the session as soon as it is declared.
func TestDeclareLaunchedAction(t *testing.T) {
	a, j := welcomePause(t, &fakeTool{name: "cursor-agent"})
	if _, err := a.DeclareLaunched(contract.Signal{Tool: "cursor-agent", Key: "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab",
		Cwd: "/home/alice/sentinel-control", Source: "startup", Action: 1050}); err != nil {
		t.Fatal(err)
	}
	if n, ok := pyjson.Int(pyjson.Obj((*j)[0][2]).Get("action")); !ok || n != 1050 {
		t.Fatalf("corps %s", pyjson.Dumps((*j)[0][2], -1))
	}
}

// The signal of a hook shim carries the spawn and the job; unreadable, they
// are ignored, never a refusal.
func TestReadWelcomeAction(t *testing.T) {
	a, _ := welcomePause(t, &fakeTool{name: "cursor-agent"})
	base := func() map[string]any {
		return map[string]any{"outil": "cursor-agent", "cle": "3c5d7e9f-aaaa-4bbb-8ccc-0123456789ab", "pid": 42,
			"cwd": "/d"}
	}
	m := base()
	m["action"], m["job"] = 1050, "3c5d7e9f"
	s, err := a.ReadWelcome(m)
	if err != nil || s.Action != 1050 || s.Job != "3c5d7e9f" {
		t.Fatalf("%+v %v", s, err)
	}
	for _, v := range []any{"1050", true, -3, 1.5} {
		m = base()
		m["action"] = v
		if s, err := a.ReadWelcome(m); err != nil || s.Action != 0 {
			t.Errorf("%v : %+v %v", v, s, err)
		}
	}
	s.Action = 0
	if DeclarationBody(s, "d", contract.System{}, false, nil).Has("action") {
		t.Error("action nulle dans la déclaration")
	}
	s.Action = 7
	if DeclarationBody(s, "d", contract.System{}, true, nil).Has("action") {
		t.Error("action dans une déclaration de pause")
	}
}
