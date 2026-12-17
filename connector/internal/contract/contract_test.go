package contract

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"agora/shared/apiv3"
)

// The agreement with the server: shared/capabilities.yaml (a flat file, read by
// regular expressions, without a YAML library), in both directions.
func TestAgreementWithCapabilitiesYaml(t *testing.T) {
	b, err := os.ReadFile("../../../shared/capabilities.yaml")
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
	if len(yaml) != 15 {
		t.Fatalf("%d capacités lues dans capacites.yaml, 15 attendues", len(yaml))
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

type headlessCatalogTool struct{ bareTool }

func (headlessCatalogTool) CatalogModels() []CatalogModel { return nil }
func (headlessCatalogTool) NotApplicable() map[string]string {
	return map[string]string{
		"agora/session.permission.answer": "runs in autonomous mode",
		"agora/host.sessions.list":        "only spawned sessions are tracked",
	}
}

func TestCapabilitiesOf(t *testing.T) {
	e := CapabilitiesOf(bareTool{}, LevelTool, "", nil)
	if len(e) != 13 { // 8 session + 5 installation (including agora/host.models.list)
		t.Fatalf("%d tool capabilities, 13 expected", len(e))
	}
	if n, ok := e["agora/session.context.read"].(No); !ok || n.Reason != "adapter nu does not implement lire_contexte()" || n.Kind != apiv3.CapabilityUnsupported {
		t.Errorf("%#v", e["agora/session.context.read"])
	}
	if n := e["agora/session.compact.trigger"].(No); n.Reason != "adapter nu does not implement compacter() : pas de commande" || n.Kind != apiv3.CapabilityUnsupported {
		t.Errorf("%#v", n)
	}
	if e := CapabilitiesOf(bareTool{}, LevelTool, ScopeInstallation, nil); len(e) != 5 {
		t.Errorf("installation scope: %d", len(e))
	}

	s := &LocalSession{Tool: "nu", Key: "k"}
	e = CapabilitiesOf(readerTool{}, LevelTool, ScopeSession, s)
	if o, ok := e["agora/session.context.read"].(Yes); !ok || o.Via != "transcript" || o.Reliability != Observed {
		t.Errorf("%#v", e["agora/session.context.read"])
	}
	if n, ok := e["agora/session.model.read"].(No); !ok || n.Reason != "unreadable precondition for lire_modele() (string)" || n.Kind != apiv3.CapabilityUnavailable {
		t.Errorf("%#v", e["agora/session.model.read"])
	}
	e = CapabilitiesOf(readerTool{}, LevelTool, ScopeSession, nil)
	d := ToDeclaration(e)
	if d.Missing["agora/session.context.read"] != "pas de session" {
		t.Errorf("%q", d.Missing["agora/session.context.read"])
	}
	if d.MissingKinds["agora/session.context.read"] != string(apiv3.CapabilityUnavailable) {
		t.Errorf("missing_kinds context.read = %q, want unavailable", d.MissingKinds["agora/session.context.read"])
	}
	if d.MissingKinds["agora/session.compact.trigger"] != string(apiv3.CapabilityUnsupported) {
		t.Errorf("missing_kinds compact.trigger = %q, want unsupported", d.MissingKinds["agora/session.compact.trigger"])
	}

	// StaticCapabilitiesOf skips live preconditions (even panicking ones).
	static := StaticCapabilitiesOf(readerTool{}, LevelTool, ScopeSession)
	if o, ok := static["agora/session.context.read"].(Yes); !ok || o.Via != "transcript" {
		t.Errorf("static context.read = %#v, want Yes", static["agora/session.context.read"])
	}
	if _, ok := static["agora/session.model.read"].(Yes); !ok {
		t.Errorf("static model.read = %#v, want Yes", static["agora/session.model.read"])
	}

	// NotApplicable and ModelCatalog (agora/host.models.list).
	hc := CapabilitiesOf(headlessCatalogTool{}, LevelTool, "", nil)
	if _, ok := hc["agora/host.models.list"].(Yes); !ok {
		t.Errorf("host.models.list = %#v, want Yes", hc["agora/host.models.list"])
	}
	if n, ok := hc["agora/session.permission.answer"].(No); !ok || n.Kind != apiv3.CapabilityNotApplicable || n.Reason != "runs in autonomous mode" {
		t.Errorf("permission.answer = %#v, want not_applicable", hc["agora/session.permission.answer"])
	}
	if n, ok := hc["agora/host.sessions.list"].(No); !ok || n.Kind != apiv3.CapabilityNotApplicable {
		t.Errorf("host.sessions.list = %#v, want not_applicable", hc["agora/host.sessions.list"])
	}
}
