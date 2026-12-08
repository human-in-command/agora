package operations

// agora relais <session> [--modele <id>] [--effort <niveau>] — the options
// read by the grammar, the body sent (same fields as agora lancer: `modele`,
// `raisonnement`), nothing without them.

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
)

func TestHandoffModelEffort(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Parse([]string{"relais", "2643", "--outil", "gemini", "--modele", "gemini-4-carbon-high", "--effort", "high"})
	if err != nil {
		t.Fatal(err)
	}
	c := HandoffBody(A(r.Args))
	if c == nil || c.Get("tool") != "gemini" || c.Get("model") != "gemini-4-carbon-high" || c.Get("reasoning") != "high" {
		t.Fatalf("corps : %+v", c)
	}
	r, _ = g.Parse([]string{"relais", "2643", "--outil", "gemini"})
	if c := HandoffBody(A(r.Args)); c == nil || c.Get("tool") != "gemini" || c.Has("model") || c.Has("reasoning") {
		t.Fatalf("--outil seul : %+v", c)
	}
	r, _ = g.Parse([]string{"relais", "2643", "--effort", "low"})
	if c := HandoffBody(A(r.Args)); c == nil || c.Has("model") || c.Get("reasoning") != "low" {
		t.Fatalf("--effort seul : %+v", c)
	}
	r, _ = g.Parse([]string{"relais", "2643", "--modele", ""})
	if c := HandoffBody(A(r.Args)); c == nil || c.Get("model") != "" || c.Has("raisonnement") {
		t.Fatalf("--modele \"\" : %+v", c)
	}
	r, _ = g.Parse([]string{"relais", "2643"})
	if c := HandoffBody(A(r.Args)); c != nil {
		t.Fatalf("sans option, un corps : %+v", c)
	}
}

func TestHandoffSendsBody(t *testing.T) {
	g, seenSet := responses(pyjson.O("relais", pyjson.O("id", int64(5)), "ligne", "x"))
	if _, err := g.handoff(A{"session": "2643", "effort": "max"}, nil); err != nil {
		t.Fatal(err)
	}
	if v := (*seenSet)[0]; v.method != "POST" || v.path != "/v2/sessions/2643/relais" {
		t.Fatalf("appel : %+v", v)
	}
	if c := sentBody(t, seenSet); c.Get("raisonnement") != "max" || c.Has("modele") {
		t.Fatalf("corps : %+v", c)
	}
}

func TestHandoffHelpSaysModelAndEffort(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	c := g.Command("handoff")
	if c == nil {
		t.Fatal("no command handoff in the grammar")
	}
	help, err := g.Help("handoff")
	if err != nil {
		t.Fatal(err)
	}
	// The options are shown under their English flag, whatever the wording.
	for _, name := range []string{"tool", "model", "effort", "level"} {
		flag := ""
		for _, o := range c.Opts {
			if o.Name == name {
				flag = o.Flags[len(o.Flags)-1]
			}
		}
		if flag == "" || !strings.Contains(help, flag+" ") {
			t.Errorf("help handoff: the option %s (%s) is missing:\n%s", name, flag, help)
		}
	}
}

func TestHandoffLevelOption(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.Parse([]string{"handoff", "2643", "--level", "coordinator"})
	if err != nil {
		t.Fatalf("parse --level coordinator: %v", err)
	}
	c := HandoffBody(A(r.Args))
	if c == nil || c.Get("level") != "coordinator" || c.Has("tool") || c.Has("model") {
		t.Fatalf("body for --level coordinator: %+v", c)
	}

	r, err = g.Parse([]string{"handoff", "2643", "--level", "helper"})
	if err != nil {
		t.Fatalf("parse --level helper: %v", err)
	}
	if c := HandoffBody(A(r.Args)); c == nil || c.Get("level") != "helper" {
		t.Fatalf("body for --level helper: %+v", c)
	}

	r, err = g.Parse([]string{"relais", "2643", "--niveau", "coordinateur"})
	if err != nil {
		t.Fatalf("parse --niveau coordinateur: %v", err)
	}
	if c := HandoffBody(A(r.Args)); c == nil || c.Get("level") != "coordinator" {
		t.Fatalf("body for --niveau coordinateur: %+v", c)
	}

	if _, err := g.Parse([]string{"handoff", "2643", "--level", "invalid-class"}); err == nil {
		t.Fatal("expected parse error for unknown --level class")
	}
}
