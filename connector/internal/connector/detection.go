// Detection: the tools installed on the machine (version), the repositories
// of each spawning tool (discovery under the confirmed roots), and the
// inventory presented to Odea.
package connector

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
	"agora/shared/apiv3"
)

// ServedTools follows `servis`: installed (or confirmed), not excluded.
func (c *Connector) ServedTools() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.servedLocked()
}

func (c *Connector) servedLocked() []string {
	var out []string
	for _, o := range c.Tools {
		n := o.Name()
		if c.states[n] != "exclu" && (c.installations[n] != nil || c.states[n] == "confirme") {
			out = append(out, n)
		}
	}
	return out
}

// Detect follows `detecter`: the installed tools and their version.
func (c *Connector) Detect() bool {
	newOnesList := map[string]*contract.Installation{}
	for _, o := range c.Tools {
		i, err := detectOn(o)
		if err != nil {
			c.Journal(fmt.Sprintf("detection of %s failed (%s)", o.Name(), err))
			i = nil
		}
		newOnesList[o.Name()] = i
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	change := len(newOnesList) != len(c.installations)
	for k, v := range newOnesList {
		a, ok := c.installations[k]
		if !ok || (a == nil) != (v == nil) || (a != nil && *a != *v) {
			change = true
		}
	}
	c.installations = newOnesList
	return change
}

func detectOn(o contract.Tool) (i *contract.Installation, err error) {
	defer func() {
		if r := recover(); r != nil {
			i, err = nil, fmt.Errorf("%T", r)
		}
	}()
	i, err = o.DetectInstallation()
	if err == nil && i != nil {
		i.Compatibility = contract.EvaluateCompatibility(o, i.Version)
	}
	return i, err
}

type machineAccount struct {
	f contract.Provider
	c contract.LocalAccount
}

// accounts follows `comptes`: each detected account (excluded ones included).
// An account whose provider does not give the identity (empty `Identifier`:
// ZCode vault without plan key, Claude without `oauthAccount`…) is not
// declared — Odea turned it into an account local to this machine, one more
// fake account (`zai:machine:<name>`). One log line, once as long as it
// lasts; the tool's sessions do not depend on it.
func (c *Connector) accounts() []machineAccount {
	var out []machineAccount
	for _, f := range c.Providers {
		l, err := f.MachineAccounts()
		if err != nil {
			c.Journal(fmt.Sprintf("accounts %s unreadable (%s)", f.Name(), err))
			continue
		}
		absent := ""
		for _, x := range l {
			if f.Identifier(x) == "" {
				absent = x.Label
				continue
			}
			out = append(out, machineAccount{f, x})
		}
		c.withoutIdentity(f.Name(), absent)
	}
	return out
}

// withoutIdentity: the log line of an account not declared for lack of identity
// (`libelle`; "": none), said once as long as it lasts.
func (c *Connector) withoutIdentity(provider, label string) {
	c.mu.Lock()
	if c.missingIdentities == nil {
		c.missingIdentities = map[string]bool{}
	}
	already := c.missingIdentities[provider]
	c.missingIdentities[provider] = label != ""
	c.mu.Unlock()
	if label != "" && !already && c.Journal != nil {
		c.Journal(fmt.Sprintf("%s accounts: identity for account %q unreadable, no account declared (tool sessions still work)", provider, label))
	}
}

func textOrNone(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Inventory follows `inventaire`.
func (c *Connector) Inventory() *pyjson.Object {
	c.mu.Lock()
	toolList := []any{}
	for _, o := range c.Tools {
		n := o.Name()
		inst := c.installations[n]
		currentState := c.states[n]
		if currentState == "" {
			currentState = "detecte"
		}
		if inst == nil && currentState == "detecte" {
			continue
		}
		var v, sv any
		if inst != nil {
			v, sv = textOrNone(inst.Version), textOrNone(inst.SourceVersion)
		}
		toolList = append(toolList, pyjson.O("tool", n, "state", words.Wire(words.Inventory, currentState),
			"installed", inst != nil, "version", v, "source_version", sv))
	}
	roots := []any{}
	if c.rules != nil {
		for _, r := range c.rules.Candidates {
			roots = append(roots, pyjson.O("path", r, "state", words.Wire(words.Inventory, ChosenState(c.choices, "racines", r))))
		}
	}
	c.mu.Unlock()
	accountList := []any{}
	for _, x := range c.accounts() {
		accountList = append(accountList, pyjson.O("provider", x.f.Name(), "label", x.c.Label,
			"state", words.Wire(words.Inventory, c.accountState(x.f, x.c)), "stable_identifier", x.f.Identifier(x.c) != ""))
	}
	return pyjson.O("tools", toolList, "roots", roots, "tool_accounts", accountList)
}

// InstallationCapabilities follows `capacites_installation`: combines live
// installation-scope capabilities with static session-scope capabilities so
// Odea knows what an installed adapter supports even with zero open sessions.
func (c *Connector) InstallationCapabilities(name string) map[string]contract.State {
	o := c.tool(name)
	c.mu.Lock()
	inst := c.installations[name]
	currentState := c.states[name]
	c.mu.Unlock()
	states := contract.CapabilitiesOf(o, contract.LevelTool, contract.ScopeInstallation, inst)
	for k, v := range contract.StaticCapabilitiesOf(o, contract.LevelTool, contract.ScopeSession) {
		if _, exists := states[k]; !exists {
			states[k] = v
		}
	}
	if y, ok := states[CapLaunch].(contract.Yes); ok && c.StarterSupported() && !y.HasMode(StarterMode) {
		y.Modes = append(append([]string(nil), y.Modes...), StarterMode)
		states[CapLaunch] = y
	}
	if currentState == "" {
		currentState = "detecte"
	}
	if currentState == "exclu" {
		for k := range states {
			states[k] = contract.No{Reason: IsExcluded, Kind: apiv3.CapabilityUnavailable}
		}
		return states
	}
	if currentState != "confirme" {
		for _, k := range Operations {
			if _, ok := states[k].(contract.Yes); ok {
				states[k] = contract.No{Reason: ToConfirm, Kind: apiv3.CapabilityUnavailable}
			}
		}
	}
	return states
}

// sessionFolders follows `dossiers_sessions`: nil if unreadable.
func (c *Connector) sessionFolders() ([]string, bool) {
	r := c.Rules()
	if r == nil || !r.Sessions {
		return []string{}, true
	}
	rep, err := c.call("GET", "/api/v3/connector/folders", nil)
	if err != nil {
		c.Journal(fmt.Sprintf("discovery: session folders unreadable (%s)", agoraErrorName(err)))
		return nil, false
	}
	var out []string
	for _, d := range pyjson.List(pyjson.Obj(rep).Get("folders")) {
		if s, ok := d.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

func agoraErrorName(err error) string {
	var r *api.Refusal
	if errors.As(err, &r) {
		return "RefusAgora"
	}
	return "AgoraInjoignable"
}

// Reread follows `relire`: discovery, then the files of the old Odea; true
// if something changed.
func (c *Connector) Reread(withAgora bool) bool {
	sessions, readList := []string{}, true
	if withAgora {
		sessions, readList = c.sessionFolders()
	}
	rules := c.Rules()
	change := false
	var launchers []string
	for _, n := range c.ServedTools() {
		if _, ok := c.tool(n).(contract.Launches); ok {
			launchers = append(launchers, n)
		}
	}
	newList := map[string]repos{}
	for _, name := range launchers {
		var explicitList []machine.Pair
		dep := pyjson.Obj(c.toolConf(name).Get("depots"))
		for _, k := range dep.Keys() {
			explicitList = append(explicitList, machine.Pair{Name: k, Path: machine.Expand(pyjson.Str(dep.Get(k)))})
		}
		lines := machine.Discover(rules, sessions, explicitList, c.Journal)
		if rules != nil {
			var guard []machine.Row
			for _, l := range lines {
				if l.Source == "configuration" || OutsideRootsExcluded(l.Path, rules) {
					guard = append(guard, l)
				}
			}
			lines = guard
		}
		lines = c.withoutStarter(lines)
		var judge func(string) bool
		if j, ok := c.tool(name).(contract.ApprovalJudge); ok {
			judge = j.ApprovalJudge()
		}
		for i := range lines {
			lines[i].ToApprove = judge != nil && !judge(lines[i].Path)
		}
		c.mu.Lock()
		before, already := c.repos[name]
		c.mu.Unlock()
		if !already || !equalLines(before.detail, lines) {
			change = true
		}
		ch := map[string]string{}
		for _, l := range lines {
			ch[l.Name] = l.Path
		}
		newList[name] = repos{lines, ch}
	}
	c.mu.Lock()
	for k, v := range newList {
		c.repos[k] = v
	}
	c.discoveredAt = time.Now()
	if !readList {
		period := 0.0
		if c.rules != nil {
			period = c.rules.EveryS
		}
		c.discoveredAt = c.discoveredAt.Add(-time.Duration(math.Max(0, period-60) * float64(time.Second)))
	}
	var report []string
	for _, o := range c.Tools {
		d, ok := c.repos[o.Name()]
		if !ok {
			continue
		}
		n := 0
		for _, l := range d.detail {
			if l.ToApprove {
				n++
			}
		}
		report = append(report, fmt.Sprintf("%s %d repo(s) (%d to approve)", o.Name(), len(d.detail), n))
	}
	c.mu.Unlock()
	if len(report) == 0 {
		c.Journal("discovery: no served tool")
	} else {
		c.Journal("discovery: " + strings.Join(report, ", "))
	}
	// the files of the old Odea, at the same pace, on the repositories just
	// read again.
	if c.detectStale() {
		change = true
	}
	return change
}

func equalLines(a, b []machine.Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Installations: what each tool detected (nil: absent), after Detect.
func (c *Connector) Installations() map[string]*contract.Installation {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]*contract.Installation{}
	for k, v := range c.installations {
		out[k] = v
	}
	return out
}

// -- odea etat --detecter (extracted from loops.go) --

// DetectionWithAgora: what the connector WOULD declare, with the user's
// choices and the sessions read from Odea, by GETs only (no write): the
// body of `PUT /api/v3/connector/installations`, the elements of `PUT
// /api/v3/connector/sessions/metrics` and the accounts (quotas not read): a
// diagnostic, writing nothing.
func DetectionWithAgora(c *Connector) (*pyjson.Object, error) {
	if _, err := c.ReadConfig(); err != nil {
		return nil, err
	}
	c.Detect()
	c.Reread(true)
	sessions, err := c.ReadSessions()
	if err != nil {
		return nil, err
	}
	ctx := &turnContext{keptList: map[string]map[string]bool{}, registries: openRegistries(c.Tools, c.ServedTools())}
	elements := []any{}
	for _, s := range sessions {
		if el := c.Item(refOf(s), ctx); el != nil {
			elements = append(elements, el.View())
		}
	}
	accountList := []any{}
	for _, it := range c.AccountItems(false) {
		accountList = append(accountList, it)
	}
	return pyjson.O("declaration", c.DeclarationBody(), "sessions", elements, "comptes", accountList), nil
}

// -- --detecter --

// LocalDetection follows `detection_locale`: what the connector knows of
// this machine, without Odea (so without the owner's choices: everything
// "to be confirmed").
func LocalDetection(c *Connector) *pyjson.Object {
	c.Detect()
	c.Reread(false)
	mp, ma, mk := c.machineDeclaration()
	installations := pyjson.New()
	sessions := []any{}
	accountList := []any{}
	for _, name := range c.ServedTools() {
		c.mu.Lock()
		i := c.installations[name]
		currentState := c.states[name]
		n := len(c.repos[name].detail)
		c.mu.Unlock()
		var bin, ver, compat any
		if i != nil {
			bin, ver = textOrNone(i.Binary), textOrNone(i.Version)
			if cv := compatibilityView(c.tool(name), i); cv != nil {
				compat = cv
			}
		}
		p, a := ToOrderedDeclaration(c.InstallationCapabilities(name))
		installations.Set(name, pyjson.O("etat", currentState, "binaire", bin, "version", ver,
			"compatibility", compat,
			"presentes", p, "absentes", a, "depots", n, "perimes", staleViewOf(c.Stale(name))))
	}
	// generic (it used to be only Claude Code, through
	// `(*claude.Claude).Registry()`) — any contract.ListsSessions capability
	// enumerates here the local sessions of its tool.
	for _, o := range c.Tools {
		if !contract.Contains(c.ServedTools(), o.Name()) {
			continue
		}
		ls, ok := o.(contract.ListsSessions)
		if !ok {
			continue
		}
		many, err := ls.ListSessions()
		if err != nil {
			continue
		}
		reg := openRegistries(c.Tools, c.ServedTools())
		for i := range many {
			s := &many[i]
			sid, pid := int64(-1), s.PID
			ref := contract.SessionRef{SessionID: &sid, SessionKey: s.Key, PID: &pid, AgentType: o.Name()}
			el := c.Item(ref, &turnContext{registries: reg, keptList: map[string]map[string]bool{}})
			var v any
			if el.Version != "" {
				v = el.Version
			}
			sessions = append(sessions, pyjson.O("outil", o.Name(), "pid", s.PID, "version", v,
				"oui", sortList(el.Present), "non", el.Missing, "mesures", el.Metrics.View()))
		}
	}
	for _, it := range c.AccountItems(false) {
		ident, _ := it.Get("identifier").(string)
		accountList = append(accountList, pyjson.O("provider", it.Get("provider"), "libelle", it.Get("label"),
			"etat", words.Local(words.Inventory, it.Get("state")), "identifiant", Hide(ident),
			"oui", sortList(pyjson.Obj(it.Get("present"))), "non", it.Get("missing")))
	}
	return pyjson.O("systeme", machine.SystemView(c.Machine.System()), "adaptateur_machine", c.Machine.Name(),
		"machine", decl(mp, ma, mk), "inventaire", c.Inventory(), "installations", installations,
		"sessions", sessions, "comptes", accountList)
}
