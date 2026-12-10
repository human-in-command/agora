package connector

// The repair of hooks at the connector's startup.

import (
	"errors"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

// hooksTool: a tool with hooks, whose state and settings are scripted.
type hooksTool struct {
	name         string
	currentState string // what Verify says
	err          error  // the error of Set
	placements   int
	binar        string
}

func (o *hooksTool) Name() string                                        { return o.name }
func (o *hooksTool) ShortName() string                                   { return o.name }
func (o *hooksTool) Label() string                                       { return o.name }
func (o *hooksTool) DetectInstallation() (*contract.Installation, error) { return nil, nil }
func (o *hooksTool) LocalSession(contract.SessionRef) (*contract.LocalSession, *contract.No) {
	return nil, &contract.No{Reason: "aucune"}
}
func (o *hooksTool) Version(*contract.LocalSession) string { return "" }
func (o *hooksTool) Verify() (string, error)               { return o.currentState, nil }
func (o *hooksTool) Remove() (string, error)               { return "", nil }
func (o *hooksTool) Install(bin string) (string, error) {
	o.placements++
	o.binar = bin
	if o.err != nil {
		return "", o.err
	}
	o.currentState = "in place"
	return "hooks " + o.name + " : posés (/x), sauvegarde /s", nil
}

func hooksConnector(tools map[*hooksTool]string, installed ...string) *Connector {
	c := &Connector{states: map[string]string{}, installations: map[string]*contract.Installation{}}
	for o, currentState := range tools {
		c.Tools = append(c.Tools, o)
		c.states[o.name] = currentState
	}
	for _, n := range installed {
		c.installations[n] = &contract.Installation{Binary: "/x/" + n}
	}
	return c
}

func TestRepairHooksInstallsMissing(t *testing.T) {
	zcode := &hooksTool{name: "zcode", currentState: "/h/.zcode/cli/config.json absent"}
	claude := &hooksTool{name: "claude-code", currentState: "in place"}
	c := hooksConnector(map[*hooksTool]string{zcode: "confirme", claude: "confirme"}, "zcode", "claude-code")
	l := c.RepairHooks()
	if zcode.placements != 1 || claude.placements != 0 {
		t.Fatalf("poses : zcode %d, claude %d", zcode.placements, claude.placements)
	}
	if !strings.HasSuffix(zcode.binar, "agora") && !strings.HasSuffix(zcode.binar, "agora.exe") {
		t.Fatalf("binaire posé : %q", zcode.binar)
	}
	if len(l) != 1 || !strings.Contains(l[0], "zcode") || !strings.Contains(l[0], "absent") || !strings.Contains(l[0], "posés") {
		t.Fatalf("journal : %q", l)
	}
	// A second time: everything is in place, nothing to say, nothing to set.
	if l := c.RepairHooks(); len(l) != 0 || zcode.placements != 1 {
		t.Fatalf("second passage : %q, %d poses", l, zcode.placements)
	}
}

func TestRepairHooksIncompleteAndNone(t *testing.T) {
	a := &hooksTool{name: "a", currentState: "incomplets (/h/settings.json)"}
	b := &hooksTool{name: "b", currentState: "aucun (outil non branché)"}
	c := hooksConnector(map[*hooksTool]string{a: "confirme", b: "confirme"}, "a", "b")
	c.RepairHooks()
	if a.placements != 1 || b.placements != 1 {
		t.Fatalf("poses : %d %d", a.placements, b.placements)
	}
}

// The owner's choice is respected: a tool excluded in Agora, still to be
// confirmed, or not installed on the machine, is not set.
func TestRepairHooksRespectsChoice(t *testing.T) {
	excluded := &hooksTool{name: "exclu", currentState: "/h/c.json absent"}
	missing := &hooksTool{name: "absent", currentState: "/h/c.json absent"}
	pending := &hooksTool{name: "pending", currentState: "/h/c.json absent"}
	c := hooksConnector(map[*hooksTool]string{excluded: "exclu", missing: "confirme", pending: "detecte"}, "exclu", "pending")
	if l := c.RepairHooks(); len(l) != 0 || excluded.placements != 0 || missing.placements != 0 || pending.placements != 0 {
		t.Fatalf("journal %q ; poses %d %d %d", l, excluded.placements, missing.placements, pending.placements)
	}
}

func TestRepairHooksFailureSaid(t *testing.T) {
	o := &hooksTool{name: "zcode", currentState: "/h/c.json absent", err: errors.New("disque plein")}
	c := hooksConnector(map[*hooksTool]string{o: "confirme"}, "zcode")
	l := c.RepairHooks()
	if len(l) != 1 || !strings.Contains(l[0], "repair failed") || !strings.Contains(l[0], "disque plein") {
		t.Fatalf("journal : %q", l)
	}
}

// joiningTool: a tool with hooks that carries contract.Joins; `ordre`
// notes the setting and the joining in the order they happen.
type joiningTool struct {
	hooksTool
	order *[]string
}

func (o *joiningTool) Install(bin string) (string, error) {
	*o.order = append(*o.order, "poser "+o.name)
	return o.hooksTool.Install(bin)
}
func (o *joiningTool) Join() { *o.order = append(*o.order, "rejoindre "+o.name) }

// RepairHooks makes the selected tools that carry it join (Codex: the
// client of its daemon), after their hooks are repaired; never an excluded
// or undetected tool.
func TestRepairHooksJoin(t *testing.T) {
	var order []string
	retained := &joiningTool{hooksTool: hooksTool{name: "codex", currentState: "incomplets (/h/hooks.json)"}, order: &order}
	excluded := &joiningTool{hooksTool: hooksTool{name: "exclu", currentState: "en place"}, order: &order}
	missing := &joiningTool{hooksTool: hooksTool{name: "absent", currentState: "en place"}, order: &order}
	c := &Connector{states: map[string]string{"codex": "confirme", "exclu": "exclu", "absent": "confirme"},
		installations: map[string]*contract.Installation{"codex": {Binary: "/x/codex"}, "exclu": {Binary: "/x/exclu"}}}
	c.Tools = []contract.Tool{retained, excluded, missing}
	c.RepairHooks()
	if strings.Join(order, ", ") != "poser codex, rejoindre codex" {
		t.Fatalf("ordre : %v", order)
	}
}

// A tool the owner confirms while the connector runs gets its hooks at once,
// once; a tool still to be confirmed does not.
func TestHookConfirmedTools(t *testing.T) {
	a := &hooksTool{name: "a", currentState: "in place"}
	b := &hooksTool{name: "b", currentState: "/h/c.json absent"}
	c := hooksConnector(map[*hooksTool]string{a: "confirme", b: "detecte"}, "a", "b")
	c.hookedTools = c.confirmedTools() // as RepairHooks leaves it at startup
	c.states["b"] = "confirme"
	if l := c.HookConfirmedTools(); len(l) != 0 || b.placements != 0 {
		t.Fatalf("without HooksOnConfirm: %q, %d set", l, b.placements)
	}
	c.HooksOnConfirm = true
	c.states["b"] = "detecte"
	if l := c.HookConfirmedTools(); len(l) != 0 || b.placements != 0 {
		t.Fatalf("still to confirm: %q, %d set", l, b.placements)
	}
	c.states["b"] = "confirme"
	if l := c.HookConfirmedTools(); len(l) != 1 || !strings.Contains(l[0], "set on confirmation") || b.placements != 1 || a.placements != 0 {
		t.Fatalf("confirmed: %q, %d set", l, b.placements)
	}
	if l := c.HookConfirmedTools(); len(l) != 0 || b.placements != 1 {
		t.Fatalf("second pass: %q, %d set", l, b.placements)
	}
}

// A tool confirmed before it is installed gets its hooks when it arrives.
func TestHookConfirmedToolsInstalledLater(t *testing.T) {
	a := &hooksTool{name: "a", currentState: "/h/c.json absent"}
	c := hooksConnector(map[*hooksTool]string{a: "confirme"})
	c.HooksOnConfirm = true
	if l := c.HookConfirmedTools(); len(l) != 0 || a.placements != 0 {
		t.Fatalf("not installed: %q, %d set", l, a.placements)
	}
	c.installations["a"] = &contract.Installation{Binary: "/x/a"}
	if l := c.HookConfirmedTools(); len(l) != 1 || a.placements != 1 {
		t.Fatalf("installed: %q, %d set", l, a.placements)
	}
}
