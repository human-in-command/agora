// The owner's choices (Agora's Machines view) on the machine's tools, roots
// and accounts, and their application to the configuration read (GET
// /api/v3/connector/config).
package connector

import (
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/update"
	"agora/connector/internal/words"
)

// Choices: the owner's choices, `{outils, racines, comptes, depots}` → key →
// state. `depots`, the checkboxes of repositories, by normalized key
// (machine.RepositoryKey); `racines_confiance` (B), the "trust new repositories"
// option of each root.
type Choices map[string]map[string]string

// choiceKinds: the kinds of choices, as kept here.
var choiceKinds = []string{"outils", "racines", "comptes", "depots", "racines_confiance"}

// choiceKeys: the key of each kind in the served configuration.
var choiceKeys = map[string]string{"outils": "tools", "racines": "roots", "comptes": "tool_accounts",
	"depots": "repositories", "racines_confiance": "trusted_roots"}

// ChosenState follows `etat_choisi` (pure): `confirme`, `exclu`, otherwise
// `detecte`.
func ChosenState(choices Choices, kind, key string) string {
	v := choices[kind][key]
	if v == "confirme" || v == "exclu" {
		return v
	}
	return "detecte"
}

// ReadChoices follows `lire_choix` (pure).
func ReadChoices(cfg any) Choices {
	o := pyjson.Obj(cfg)
	out := Choices{}
	for _, g := range choiceKinds {
		out[g] = map[string]string{}
		gr := pyjson.Obj(o.Get(choiceKeys[g]))
		for _, k := range gr.Keys() {
			if v, ok := words.Local(words.Inventory, gr.Get(k)).(string); ok && (v == "confirme" || v == "exclu") {
				if g == "depots" {
					if k = machine.RepositoryKey(k); k == "" {
						continue
					}
				}
				out[g][k] = v
			}
		}
	}
	return out
}

// TrustedRoots (B): the confirmed roots that carry the "trust new
// repositories" option, sorted. Pure.
func TrustedRoots(choices Choices) []string {
	var out []string
	for r, e := range choices["racines"] {
		if e == "confirme" && choices["racines_confiance"][r] == "confirme" {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

// RepositoryApproved: is the repository approved in Agora? Its checkbox is
// authoritative (ticked yes, unticked no); without a checkbox, it is
// approved under a trusted root (B). The judge of
// contract.RepositoryApproval, the counterpart of the server's
// `approbation_depot`.
func (c *Connector) RepositoryApproved(repo string) bool {
	k := machine.RepositoryKey(repo)
	if k == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.choices["depots"][k] {
	case "confirme":
		return true
	case "exclu":
		return false
	}
	_, ok := machine.UnderRepositoryRoot(k, TrustedRoots(c.choices))
	return ok
}

func equalChoices(a, b Choices) bool {
	for _, g := range choiceKinds {
		if len(a[g]) != len(b[g]) {
			return false
		}
		for k, v := range a[g] {
			if b[g][k] != v {
				return false
			}
		}
	}
	return true
}

func checkedList(states map[string]string) int {
	n := 0
	for _, v := range states {
		if v == "confirme" {
			n++
		}
	}
	return n
}

// EffectiveRules follows `regles_effectives` (pure): only the CONFIRMED
// roots are used; the others are kept for the inventory.
func EffectiveRules(rawOnes *contract.Rules, choices Choices) *contract.Rules {
	if rawOnes == nil {
		return nil
	}
	r := *rawOnes
	r.Candidates = append([]string(nil), rawOnes.Roots...)
	r.Roots, r.ToConfirm, r.Excluded = []string{}, []string{}, []string{}
	for _, c := range r.Candidates {
		switch ChosenState(choices, "racines", c) {
		case "confirme":
			r.Roots = append(r.Roots, c)
		case "detecte":
			r.ToConfirm = append(r.ToConfirm, c)
		case "exclu":
			r.Excluded = append(r.Excluded, c)
		}
	}
	return &r
}

// OutsideRootsExcluded follows `hors_racines_exclues` (pure).
func OutsideRootsExcluded(path string, r *contract.Rules) bool {
	if _, ok := machine.UnderRoot(path, r.Excluded); !ok {
		return true
	}
	_, ok := machine.UnderRoot(path, r.Roots)
	return ok
}

// IgnoredSettings follows `reglages_ignores` (pure).
func IgnoredSettings(conf *pyjson.Object) []string {
	var out []string
	for _, g := range []string{"outils", "comptes"} {
		gr := pyjson.Obj(conf.Get(g))
		for _, k := range gr.Keys() {
			if b, ok := gr.Get(k).(bool); ok && !b {
				out = append(out, g+"."+k+" = false no longer excludes: exclude in Agora's Machines view")
			}
		}
	}
	return out
}

// MetricsConf follows `conf_mesures`: nil if `"mesures": false`.
func MetricsConf(conf *pyjson.Object) *float64 {
	var raw any = pyjson.New()
	if conf.Has("mesures") {
		raw = conf.Get("mesures")
	}
	if b, ok := raw.(bool); ok && !b {
		return nil
	}
	tick := MetricsTickS
	if v := pyjson.Obj(raw).Get("toutes_les_s"); pyjson.Truthy(v) {
		if f, ok := pyFloat(v); ok {
			tick = f
		}
	}
	t := math.Max(MinMetricsTickS, tick)
	return &t
}

func pyFloat(v any) (float64, bool) {
	if s, ok := v.(string); ok {
		var f float64
		_, err := fmt.Sscan(strings.TrimSpace(s), &f)
		return f, err == nil
	}
	if b, ok := v.(bool); ok {
		if b {
			return 1, true
		}
		return 0, true
	}
	return pyjson.Number(v)
}

// Hide follows `masquer`: an abbreviated account identifier.
func Hide(ident string) any {
	if ident == "" {
		return nil
	}
	parts := strings.Split(ident, ":")
	for i, p := range parts {
		if i > 0 {
			r := []rune(p)
			if len(r) > 4 {
				r = r[:4]
			}
			parts[i] = string(r) + "…"
		}
	}
	return strings.Join(parts, ":")
}

// ReadConf follows `lire_conf`: missing → empty object; unreadable → error.
func ReadConf(path string) (*pyjson.Object, error) {
	p := machine.Expand(path)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return pyjson.New(), nil
	}
	if err != nil {
		return nil, err
	}
	v, err := pyjson.Load(b)
	if err != nil {
		return nil, err
	}
	o := pyjson.Obj(v)
	if o == nil {
		return nil, errors.New("JSON object expected")
	}
	return config.Internal(o), nil
}

// ApplyConfig follows `appliquer_configuration`; true if
// something changed (it must be discovered and declared again).
func (c *Connector) ApplyConfig(cfg any) bool {
	choices := ReadChoices(cfg)
	o := pyjson.Obj(cfg)
	name := ""
	if v := o.Get("machine"); pyjson.Truthy(v) {
		name = pyjson.Str(v)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	change := !equalChoices(choices, c.choices) || name != c.machineName
	c.choices, c.machineName = choices, name
	c.configVersion = o.Get("version")
	states := map[string]string{}
	for _, x := range c.Tools {
		states[x.Name()] = ChosenState(choices, "outils", x.Name())
	}
	c.states = states
	c.rules = EffectiveRules(c.rawRules, choices)
	c.configToReread = false
	return change
}

// ReadConfig follows `lire_configuration`.
func (c *Connector) ReadConfig() (bool, error) {
	cfg, err := c.call("GET", "/api/v3/connector/config", nil)
	if err != nil {
		var r *api.Refusal
		if !errors.As(err, &r) || r.Code != 404 {
			return false, err
		}
		c.Journal("config: not served by Agora (legacy server) — everything remains pending confirmation")
		cfg = nil
	}
	change := c.ApplyConfig(cfg)
	if o := pyjson.Obj(cfg); o != nil && c.ConfigFile != "" {
		if key, _ := o.Get("publication_key").(string); strings.TrimSpace(key) != "" {
			if pinnedOne, err := update.PinPublicationKey(c.ConfigFile, key); err != nil {
				c.Journal(fmt.Sprintf("signing key: %v", err))
			} else if pinnedOne {
				c.Journal("Ed25519 signing key pinned in config.json (TOFU)")
			}
		}
	}
	if change {
		c.mu.Lock()
		var states []string
		for _, o := range c.Tools {
			st := c.states[o.Name()]
			switch st {
			case "confirme":
				st = "confirmed"
			case "exclu":
				st = "excluded"
			case "detecte":
				st = "detected"
			}
			states = append(states, o.Name()+" "+st)
		}
		l := "no tool"
		if len(states) > 0 {
			l = strings.Join(states, ", ")
		}
		c.Journal(fmt.Sprintf("owner choices applied (version %s): %d tool(s), %d root(s), %d account(s), %d project(s) enabled; %s",
			pyjson.Str(c.configVersion), checkedList(c.choices["outils"]), checkedList(c.choices["racines"]), checkedList(c.choices["comptes"]),
			checkedList(c.choices["depots"]), l))
		c.mu.Unlock()
	}
	return change, nil
}

// RawRules: the discovery rules of the local configuration (nil:
// discovery turned off), before the owner's choices.
func (c *Connector) RawRules() *contract.Rules {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rawRules
}

// MachineName: the machine's name in Agora ("" as long as the configuration
// has not been read).
func (c *Connector) MachineName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.machineName
}
