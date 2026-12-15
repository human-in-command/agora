// Declaration to Odea (PUT /api/v3/connector/installations): the fingerprint of the
// binary, the body of the declaration and its formatting (capabilities,
// spawned sessions, tree).
package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/version"
	"agora/connector/internal/words"
)

// Fingerprint: the short fingerprint of the binary (12 characters of its
// sha256). The installed binary is read again at its fixed path
// (~/.odea/bin/odea): an update replaces it by rename, and /proc/self/exe
// would then follow the old file, now odea.precedent.
func Fingerprint() string {
	h := sha256.New()
	exe, err := os.Executable()
	if ch, e := state.Here(); err == nil && e == nil && filepath.Dir(exe) == ch.Bin {
		exe = ch.Binary
	}
	if err == nil {
		if f, err := os.Open(exe); err == nil {
			_, _ = io.Copy(h, f)
			f.Close()
		}
	}
	if err != nil {
		h.Write([]byte("absent"))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (c *Connector) machineDeclaration() (*pyjson.Object, *pyjson.Object, *pyjson.Object) {
	return ToOrderedDeclarationWithKinds(contract.CapabilitiesOf(c.Machine, contract.LevelMachine, contract.ScopeMachine, c.Rules()))
}

func decl(p, a, mk *pyjson.Object) *pyjson.Object {
	o := pyjson.O("present", p, "missing", a)
	if mk != nil && len(mk.Keys()) > 0 {
		o.Set("missing_kinds", mk)
	}
	return o
}

// modelsView: the declared form of a catalogue — a bare string for a bare
// entry (the usual case), the described object `{id, label?, default?,
// window?}` otherwise: NO other field, the server route is `extra=forbid`
// (the pattern of the `modes` incident). The context window when the tool's
// source says it (0: the field stays absent). contract.MaxModels at most.
func modelsView(l []contract.CatalogModel) []any {
	out := []any{}
	for i, m := range l {
		if i >= contract.MaxModels {
			break
		}
		if m.Label == "" && !m.Default && m.Window == 0 {
			out = append(out, m.ID)
			continue
		}
		o := pyjson.O("id", m.ID)
		if m.Label != "" {
			o.Set("label", m.Label)
		}
		if m.Default {
			o.Set("default", true)
		}
		if m.Window > 0 {
			o.Set("window", m.Window)
		}
		out = append(out, o)
	}
	return out
}

// toolSubscriptions: tool -> a fingerprint of the account it runs on, for the tools whose
// account is known for sure (one account, not excluded). Odea shares the models of a tool
// between the machines of one subscription; the account's identifier itself stays here. A
// tool whose models the user set in this machine's configuration is left out by the caller:
// that list is a choice.
func (c *Connector) toolSubscriptions() map[string]string {
	subs, _ := c.toolSubscriptionData()
	return subs
}

type resolvedToolAccount struct {
	provider contract.Provider
	account  contract.LocalAccount
	key      string
}

// toolSubscriptionData: the fingerprints above, and tool -> the provider of
// the account it runs on when every account serving it agrees on the provider
// (several accounts of one provider still name it). The provider is declared
// with the installation so Odea binds it to that provider's account, even
// when it is not the tool's native provider.
func (c *Connector) toolSubscriptionData() (map[string]string, map[string]string) {
	return c.toolSubscriptionDataFrom(c.accounts())
}

func (c *Connector) toolSubscriptionDataFrom(accounts []machineAccount) (map[string]string, map[string]string) {
	keys := map[string]string{}
	several := map[string]bool{}
	providers := map[string]string{}
	severalProviders := map[string]bool{}
	for _, x := range accounts {
		key := c.AccountKey(x.f, x.c)
		if key == "" || c.accountState(x.f, x.c) == "exclu" {
			continue
		}
		for _, tool := range x.c.Tools {
			if k, ok := keys[tool]; ok && k != key {
				several[tool] = true
			}
			keys[tool] = key
			if x.c.Provider != "" {
				if p, ok := providers[tool]; ok && p != x.c.Provider {
					severalProviders[tool] = true
				}
				providers[tool] = x.c.Provider
			}
		}
	}
	out := map[string]string{}
	for tool, key := range keys {
		if !several[tool] {
			sum := sha256.Sum256([]byte(key))
			out[tool] = hex.EncodeToString(sum[:8])
		}
	}
	for tool := range severalProviders {
		delete(providers, tool)
	}
	return out, providers
}

// toolAccountsMap groups non-excluded machine accounts with stable identifiers
// by the tool names they serve.
func (c *Connector) toolAccountsMap(accounts []machineAccount) map[string][]resolvedToolAccount {
	out := map[string][]resolvedToolAccount{}
	for _, x := range accounts {
		key := c.AccountKey(x.f, x.c)
		if key == "" || c.accountState(x.f, x.c) == "exclu" {
			continue
		}
		for _, tool := range x.c.Tools {
			out[tool] = append(out[tool], resolvedToolAccount{
				provider: x.f,
				account:  x.c,
				key:      key,
			})
		}
	}
	return out
}

// mergeCatalogModels merges per-account model lists into a single deduplicated
// installation catalog capped at contract.MaxModels.
func mergeCatalogModels(lists [][]contract.CatalogModel) []contract.CatalogModel {
	var out []contract.CatalogModel
	seen := map[string]bool{}
	for _, l := range lists {
		for _, m := range l {
			if m.ID == "" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			out = append(out, m)
			if len(out) >= contract.MaxModels {
				return out
			}
		}
	}
	return out
}

// buildInstallationAccounts builds the `accounts[]` payload expected by
// PUT /api/v3/connector/installations (#462), including per-account model
// catalogs and local capacity/readiness metadata.
func buildInstallationAccounts(tool contract.Tool, toolAccounts []resolvedToolAccount, fallbackModels []contract.CatalogModel) ([]any, [][]contract.CatalogModel) {
	if len(toolAccounts) == 0 {
		return nil, nil
	}
	multiCat, hasMultiCat := tool.(contract.MultiAccountCatalog)
	out := make([]any, 0, len(toolAccounts))
	perAccountModels := make([][]contract.CatalogModel, 0, len(toolAccounts))
	for _, ra := range toolAccounts {
		prov := strings.TrimSpace(ra.account.Provider)
		if prov == "" {
			prov = strings.TrimSpace(ra.provider.Name())
		}
		accType := strings.TrimSpace(ra.account.Type)
		if accType == "" {
			accType = "subscription"
		}
		entry := pyjson.O(
			"provider", prov,
			"account_key", ra.key,
			"account_label", ra.account.Label,
			"account_type", accType,
		)
		if tier := strings.TrimSpace(ra.account.BillingTier); tier != "" {
			entry.Set("billing_tier", tier)
		}

		var accModels []contract.CatalogModel
		switch {
		case len(ra.account.Models) > 0:
			accModels = ra.account.Models
		case hasMultiCat:
			accModels = multiCat.CatalogModelsFor(prov)
		case len(toolAccounts) == 1 && len(fallbackModels) > 0:
			accModels = fallbackModels
		}
		if len(accModels) > 0 {
			entry.Set("models", modelsView(accModels))
			perAccountModels = append(perAccountModels, accModels)
		}

		if st := ra.account.LocalStatus; st != nil {
			entry.Set("available", st.Available)
			if st.Status != "" {
				entry.Set("status", st.Status)
			}
			if st.Warm != nil {
				entry.Set("warm", *st.Warm)
			}
			if st.MaxSlots != nil && *st.MaxSlots > 0 {
				entry.Set("max_slots", *st.MaxSlots)
			}
			if st.AvailableSlots != nil && *st.AvailableSlots >= 0 {
				entry.Set("available_slots", *st.AvailableSlots)
			}
		}
		out = append(out, entry)
	}
	return out, perAccountModels
}

// DeclarationBody follows `corps_declaration`.
func (c *Connector) DeclarationBody() *pyjson.Object {
	inst := []any{}
	c.mu.Lock()
	var excludedList []string
	for _, o := range c.Tools {
		if c.states[o.Name()] == "exclu" && c.installations[o.Name()] != nil {
			excludedList = append(excludedList, o.Name())
		}
	}
	names := append(c.servedLocked(), excludedList...)
	c.mu.Unlock()
	allAccounts := c.accounts()
	subscriptions, providers := c.toolSubscriptionDataFrom(allAccounts)
	accountsByTool := c.toolAccountsMap(allAccounts)
	for _, name := range names {
		c.mu.Lock()
		i := c.installations[name]
		currentState := c.states[name]
		dep := c.repos[name].detail
		c.mu.Unlock()
		oc := c.toolConf(name)
		var v any
		if i != nil {
			v = textOrNone(i.Version)
		}
		p, a, mk := ToOrderedDeclarationWithKinds(c.InstallationCapabilities(name))
		depL := []any{}
		modelList := []any{}
		staleList := []any{}
		gapList := []any{}
		var accountsList []any
		if !contract.Contains(excludedList, name) {
			for k, l := range dep {
				if k >= 500 {
					break
				}
				depL = append(depL, pyjson.O("name", l.Name, "path", l.Path,
					"source", words.Wire(words.RepositorySource, l.Source), "to_approve", l.ToApprove))
			}
			t := c.tool(name)
			toolAccounts := accountsByTool[name]
			var fallbackCatalog []contract.CatalogModel
			// the tool's model catalogue, what the server validates at each
			// choice of model at spawn.
			if aware, ok := t.(contract.AccountProvider); ok {
				aware.WireAccountProvider(providers[name])
			}
			if _, isMulti := t.(contract.MultiAccountCatalog); isMulti && len(toolAccounts) > 0 {
				var perAcc [][]contract.CatalogModel
				accountsList, perAcc = buildInstallationAccounts(t, toolAccounts, nil)
				modelList = modelsView(mergeCatalogModels(perAcc))
			} else {
				if cat, ok := t.(contract.ModelCatalog); ok {
					fallbackCatalog = cat.CatalogModels()
					modelList = modelsView(fallbackCatalog)
				}
				if len(toolAccounts) > 0 {
					accountsList, _ = buildInstallationAccounts(t, toolAccounts, fallbackCatalog)
				}
			}
			// the files of the old Odea the tool reads, for the welcome
			// sheet (path, lines, patterns; never the content).
			staleList = staleViewOf(c.Stale(name))
			// what the tool says differently from Odea, which the welcome
			// sheet of one of its sessions shows (texts of the adapter).
			gapList = gapsView(t)
		}
		perm := pyjson.Or(oc.Get("permission"), "bypassPermissions")
		entry := pyjson.O("tool", name, "version", v, "state", words.Wire(words.Inventory, textOrNone(currentState)),
			"present", p, "missing", a)
		if mk != nil && len(mk.Keys()) > 0 {
			entry.Set("missing_kinds", mk)
		}
		entry.Set("repositories", depL)
		entry.Set("permission", perm)
		entry.Set("models", modelList)
		entry.Set("stale", staleList)
		entry.Set("gaps", gapList)
		if len(modelList) > 0 && len(contract.ConfModels(oc)) == 0 {
			if s := subscriptions[name]; s != "" {
				entry.Set("subscription", s)
			}
		}
		if p := providers[name]; p != "" {
			entry.Set("provider", p)
		}
		if len(accountsList) > 0 {
			entry.Set("accounts", accountsList)
		}
		inst = append(inst, entry)
	}
	mp, ma, mk := c.machineDeclaration()
	roots := []any{}
	if r := c.Rules(); r != nil {
		for _, x := range r.Roots {
			roots = append(roots, x)
		}
	}
	return pyjson.O("contract", contract.CONTRACT,
		"connector", pyjson.O("version", version.Version, "fingerprint", c.Fingerprint),
		"machine", decl(mp, ma, mk), "roots", roots, "inventory", c.Inventory(), "installations", inst,
		"system", machine.SystemView(c.Machine.System()))
}

// Declare follows `declarer`.
func (c *Connector) Declare() error {
	r, err := c.call("PUT", "/api/v3/connector/installations", c.DeclarationBody())
	if err != nil {
		return err
	}
	ro := pyjson.Obj(r)
	var l []string
	for _, x := range pyjson.List(ro.Get("installations")) {
		i := pyjson.Obj(x)
		st := pyjson.Str(i.Get("state"))
		switch st {
		case "confirme":
			st = "confirmed"
		case "exclu":
			st = "excluded"
		case "detecte":
			st = "detected"
		}
		l = append(l, fmt.Sprintf("%s %s (%s, %d repo(s))", pyjson.Str(i.Get("tool")), pyjson.Str(i.Get("version")),
			st, len(pyjson.List(i.Get("repositories")))))
	}
	if len(l) == 0 {
		c.Journal("declare: no tool")
	} else {
		c.Journal("declare: " + strings.Join(l, ", "))
	}
	for _, x := range pyjson.List(ro.Get("ignored")) {
		c.Journal("declaration: field ignored by Odea: " + pyjson.Str(x))
	}
	return nil
}

// sortList: the keys of a declaration, sorted (`sorted(presentes)`).
func sortList(o *pyjson.Object) []any {
	k := o.Keys()
	sort.Strings(k)
	out := make([]any, len(k))
	for i, x := range k {
		out[i] = x
	}
	return out
}

// ToOrderedDeclaration: like contract.ToDeclaration, as ordered objects in
// the order of the vocabulary (the order of the methods of the Python
// interface): `{"present": {...}, "missing": {...}}`.
func ToOrderedDeclaration(states map[string]contract.State) (present, missing *pyjson.Object) {
	present, missing, _ = ToOrderedDeclarationWithKinds(states)
	return present, missing
}

// ToOrderedDeclarationWithKinds returns ordered present, missing, and
// missing_kinds objects in vocabulary order.
func ToOrderedDeclarationWithKinds(states map[string]contract.State) (present, missing, missingKinds *pyjson.Object) {
	present, missing, missingKinds = pyjson.New(), pyjson.New(), pyjson.New()
	d := contract.ToDeclaration(states)
	for _, c := range contract.Vocabulary {
		if v, ok := d.Present[c.ID]; ok {
			o := pyjson.O("via", v["via"], "reliability", v["reliability"])
			if p, ok := v["precision"]; ok {
				o.Set("precision", p)
			}
			// the sub-capabilities, in the entry itself.
			if m, ok := v["modes"].([]string); ok && len(m) > 0 {
				l := make([]any, len(m))
				for i, x := range m {
					l[i] = x
				}
				o.Set("modes", l)
			}
			present.Set(c.ID, o)
		}
		if r, ok := d.Missing[c.ID]; ok {
			missing.Set(c.ID, r)
		}
		if k, ok := d.MissingKinds[c.ID]; ok {
			missingKinds.Set(c.ID, k)
		}
	}
	return present, missing, missingKinds
}

// launchedData follows `LaunchedSession.donnees`: the known fields only.
func launchedData(s *contract.LaunchedSession) *pyjson.Object {
	o := pyjson.O("job", s.Job, "name", s.Name, "via", s.Via)
	if s.SessionKey != "" {
		o.Set("session_key", s.SessionKey)
	}
	if s.PID != 0 {
		o.Set("pid", s.PID)
	}
	if s.URL != "" {
		o.Set("url", s.URL)
	}
	return o
}

// treeView: the JSON form of contract.Tree (Browse), empty fields omitted
// as in the former direct formatting as pyjson.Object.
func treeView(a *contract.Tree) *pyjson.Object {
	entries := make([]any, 0, len(a.Entries))
	for _, e := range a.Entries {
		o := pyjson.O("name", e.Name, "path", e.Path, "repository", e.Repository)
		if e.WithToApprove {
			o.Set("to_approve", e.ToApprove)
		}
		entries = append(entries, o)
	}
	var current, parent any
	if a.Path != "" {
		current = a.Path
	}
	if a.Parent != "" {
		parent = a.Parent
	}
	out := pyjson.O("path", current, "parent", parent, "entries", entries, "truncated", a.Truncate, "repository", a.Repository)
	if a.WithToApprove {
		out.Set("to_approve", a.ToApprove)
	}
	return out
}

// gapsView: the deviations the tool's adapter declares
// (contract.ToolGaps), `[]` without them.
func gapsView(o contract.Tool) []any {
	out := []any{}
	if e, ok := o.(contract.ToolGaps); ok {
		for _, x := range e.Gaps() {
			out = append(out, pyjson.O("instruction", x.Instruction, "reading", x.Reading, "when", x.When))
		}
	}
	return out
}

// compatibilityView returns the wire-ready /api/v3/ compatibility payload for
// an installation, or nil when the tool is absent or declares no tested range.
// Kept separate from DeclarationBody until the server schema accepts the field.
func compatibilityView(o contract.Tool, inst *contract.Installation) *pyjson.Object {
	if o == nil || inst == nil {
		return nil
	}
	comp := inst.Compatibility
	if comp.Status == "" {
		comp = contract.EvaluateCompatibility(o, inst.Version)
	}
	return comp.View()
}
