package contract

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The agreement with the server: v2/capacites.yaml (a flat file, read by
// regular expressions, without a YAML library), in both directions.
func TestAgreementWithCapabilitiesYaml(t *testing.T) {
	b, err := os.ReadFile("../../../sentinel_agora/v2/capacites.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if i := strings.Index(text, "\nmodeles:"); i >= 0 {
		text = text[:i]
	}
	block := regexp.MustCompile(`(?m)^  (agora/[a-z_.]+):\n((?:    .*\n|\s*#.*\n)+)`)
	field := func(body, name string) string {
		m := regexp.MustCompile(`(?m)^    ` + name + `: (.+)$`).FindStringSubmatch(body)
		if m == nil {
			return ""
		}
		return strings.TrimSpace(m[1])
	}
	type row struct{ level, scope, method string }
	yaml := map[string]row{}
	var order []string
	for _, m := range block.FindAllStringSubmatch(text, -1) {
		yaml[m[1]] = row{field(m[2], "niveau"), field(m[2], "portee"), field(m[2], "methode")}
		order = append(order, m[1])
	}
	if len(yaml) != 16 {
		t.Fatalf("%d capacités lues dans capacites.yaml, 16 attendues", len(yaml))
	}
	if len(Vocabulary) != len(yaml) {
		t.Errorf("vocabulaire Go : %d, yaml : %d", len(Vocabulary), len(yaml))
	}
	for i, c := range Vocabulary {
		y, ok := yaml[c.ID]
		if !ok {
			t.Errorf("%s : absente de capacites.yaml", c.ID)
			continue
		}
		if (row{c.Level, c.Scope, c.Method}) != y {
			t.Errorf("%s : Go %v, yaml %v", c.ID, row{c.Level, c.Scope, c.Method}, y)
		}
		if i < len(order) && order[i] != c.ID {
			t.Errorf("ordre : Go %s, yaml %s", c.ID, order[i])
		}
	}
}

type bareTool struct{}

func (bareTool) Name() string                                 { return "nu" }
func (bareTool) ShortName() string                            { return "nu" }
func (bareTool) DetectInstallation() (*Installation, error)   { return nil, nil }
func (bareTool) LocalSession(SessionRef) (*LocalSession, *No) { return nil, nil }
func (bareTool) Version(*LocalSession) string                 { return "" }
func (bareTool) WhyNot() map[string]string {
	return map[string]string{"agora/session.compact.trigger": "pas de commande"}
}

type readerTool struct{ bareTool }

func (readerTool) ReadContext(*LocalSession) (*Context, error) { return nil, nil }
func (readerTool) ReadContextCondition(s *LocalSession) string {
	if s == nil {
		return "pas de\n session"
	}
	return ""
}
func (readerTool) ReadModel(*LocalSession) (string, error) { return "", nil }
func (readerTool) ReadModelCondition(*LocalSession) string { panic("cassée") }
func (readerTool) AllMeans() map[string]Means {
	return map[string]Means{"agora/session.context.read": {"transcript", Observed}}
}

func TestCapabilitiesOf(t *testing.T) {
	e := CapabilitiesOf(bareTool{}, LevelTool, "", nil)
	if len(e) != 13 { // + agora/session.permission.answer
		t.Fatalf("%d capacités d'outil, 13 attendues", len(e))
	}
	if n, ok := e["agora/session.context.read"].(No); !ok || n.Reason != "adapter nu does not implement lire_contexte()" {
		t.Errorf("%#v", e["agora/session.context.read"])
	}
	if n := e["agora/session.compact.trigger"].(No); n.Reason != "adapter nu does not implement compacter() : pas de commande" {
		t.Errorf("%q", n.Reason)
	}
	if e := CapabilitiesOf(bareTool{}, LevelTool, ScopeInstallation, nil); len(e) != 4 {
		t.Errorf("portée installation : %d", len(e))
	}

	s := &LocalSession{Tool: "nu", Key: "k"}
	e = CapabilitiesOf(readerTool{}, LevelTool, ScopeSession, s)
	if o, ok := e["agora/session.context.read"].(Yes); !ok || o.Via != "transcript" || o.Reliability != Observed {
		t.Errorf("%#v", e["agora/session.context.read"])
	}
	if n, ok := e["agora/session.model.read"].(No); !ok || n.Reason != "unreadable precondition for lire_modele() (string)" {
		t.Errorf("%#v", e["agora/session.model.read"])
	}
	e = CapabilitiesOf(readerTool{}, LevelTool, ScopeSession, nil)
	d := ToDeclaration(e)
	if d.Missing["agora/session.context.read"] != "pas de session" {
		t.Errorf("%q", d.Missing["agora/session.context.read"])
	}
}
