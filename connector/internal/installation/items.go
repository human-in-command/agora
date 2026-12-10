// Package installation carries `agora installer`, `agora enroler` and `agora
// desinstaller`: detection, confirmation (local page or numbered text),
// sending back the choices, setting up the three pointers (service, tool
// hooks, link on the PATH) and removing them.
//
// The machine's name, its tools and its folders are asked, pre-ticked; the user
// unticks, then validates. The rest keeps its default and is set later on
// Agora's Machines screen: accounts are read, Docker environments left out, and
// a repository is approved only if Claude Code already trusts it.
package installation

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"agora/connector/internal/words"
)

// The kinds of elements presented for confirmation.
const (
	KindTool        = "outil"         // plug in a tool (Claude Code, ZCode)
	KindRoot        = "racine"        // a folder where to look for repositories
	KindAccount     = "compte"        // a provider account
	KindEnvironment = "environnement" // an environment to exclude (Docker…): ticked = excluded
	// KindLegacy: a recognized leftover of the old installation of Agora:
	// ticked = deleted; never ticked by default.
	KindLegacy = "ancien"
	// KindRepository: the checkbox of a repository: ticked, Claude Code and
	// cursor-agent can be spawned there and receive trust. Ticked by default
	// only if Claude Code already trusts it.
	KindRepository = "depot"
	// KindTrustedRoot: the "trust new repositories" option of a root
	// (B): ticked, any repository under it is approved without an action,
	// except an unticked repository. Never ticked by default.
	KindTrustedRoot = "racine_confiance"
)

// Item: a line of the confirmation. `Key` is what goes to Agora (tool
// name, path, account key): that of an account is never shown (`Secret`),
// the page and the text only see its label.
type Item struct {
	ID      string `json:"id"`
	Kind    string `json:"genre"`
	Key     string `json:"-"`
	Label   string `json:"libelle"`
	Detail  string `json:"detail,omitempty"`
	Checked bool   `json:"coche"`
	// implicit: a repository ticked by default because a trusted root
	// approves it (B); left ticked, nothing is sent for it.
	implicit bool
	// trusted: a repository ticked only because Claude Code already trusts it.
	trusted bool
}

// Detection: what the installation found on the machine (read only).
type Detection struct {
	// MachineName: the name proposed if we enroll (editable); otherwise the
	// name under which the machine is already enrolled.
	MachineName string   `json:"machine"`
	Enrolled    bool     `json:"enrolee"`
	Items       []Item   `json:"elements"`
	Notes       []string `json:"notes,omitempty"`
	// KnownTools: when no tool was found, the names of those Agora connects.
	KnownTools []string `json:"outils_connus,omitempty"`
	// Approved: the repositories Agora will approve because Claude Code already
	// trusts them. They are not asked, so the page and the text say them.
	Approved []string `json:"approuves,omitempty"`
	// legacy: the recognized old installation; element `ancien:<i>` is its
	// i-th element.
	legacy *LegacyInstall
	// Verification: the check of the machine name with Agora before
	// validation; nil: no code.
	Verification *NameCheck `json:"verification,omitempty"`
	verify       func(name string) *NameCheck
	// binaries: the path of each detected tool (written in config.json,
	// `tools.<outil>.binary`).
	binaries map[string]string
}

// CheckedLegacy: the indexes of the ticked elements of the old installation.
func (dc Decisions) CheckedLegacy(d *Detection) func(int) bool {
	return func(i int) bool { return dc.IsChecked(fmt.Sprintf("ancien:%d", i)) }
}

// CleanupRequested: at least one element of the old installation ticked.
func (dc Decisions) CleanupRequested(d *Detection) bool {
	for _, e := range d.Items {
		if e.Kind == KindLegacy && dc.IsChecked(e.ID) {
			return true
		}
	}
	return false
}

// Item: the element with the given identifier (nil otherwise).
func (d *Detection) Item(id string) *Item {
	for i := range d.Items {
		if d.Items[i].ID == id {
			return &d.Items[i]
		}
	}
	return nil
}

// nameTaken: why this name, asked again to Agora, cannot be enrolled; empty when
// it can.
func (d *Detection) nameTaken(name string) string {
	if d.Enrolled || d.verify == nil {
		return ""
	}
	if v := d.verify(name); v.refused() {
		return v.Message
	}
	return ""
}

// Decisions: what the user validated.
type Decisions struct {
	MachineName string
	Checked     map[string]bool // id → ticked
}

// DefaultDecisions: everything as detected (`--oui`).
func DefaultDecisions(d *Detection) Decisions {
	out := Decisions{MachineName: d.MachineName, Checked: map[string]bool{}}
	for _, e := range d.Items {
		out.Checked[e.ID] = e.Checked
	}
	return out
}

// Uncheck: the decisions with these identifiers unticked; an unknown
// identifier is refused (nothing is changed).
func Uncheck(d *Detection, ids []string, name string) (Decisions, error) {
	out := DefaultDecisions(d)
	for _, id := range ids {
		if _, ok := out.Checked[id]; !ok {
			return Decisions{}, fmt.Errorf("unknown item: %q", id)
		}
		out.Checked[id] = false
	}
	if name != "" {
		out.MachineName = name
	}
	return out, nil
}

// Check: ticks these identifiers (those detection leaves unticked: the old
// installation); an unknown identifier is refused.
func Check(d *Detection, dc *Decisions, ids []string) error {
	for _, id := range ids {
		if _, ok := dc.Checked[id]; !ok {
			return fmt.Errorf("unknown item: %q", id)
		}
	}
	for _, id := range ids {
		dc.Checked[id] = true
	}
	return nil
}

// IsChecked: is the element selected?
func (dc Decisions) IsChecked(id string) bool { return dc.Checked[id] }

// RetainedTools: the names of the ticked tools.
func (dc Decisions) RetainedTools(d *Detection) map[string]bool {
	out := map[string]bool{}
	for _, e := range d.Items {
		if e.Kind == KindTool && dc.IsChecked(e.ID) {
			out[e.Key] = true
		}
	}
	return out
}

// Exclusions: the paths of the environments to exclude (ticked).
func (dc Decisions) Exclusions(d *Detection) []string {
	var out []string
	for _, e := range d.Items {
		if e.Kind == KindEnvironment && dc.IsChecked(e.ID) {
			out = append(out, e.Key)
		}
	}
	return out
}

// ChoicesBody: the choices of `PUT /api/v3/connector/choices` — each tool, root, account
// and repository as `confirme` (ticked) or `exclu` (unticked); each ticked
// environment as an `exclue` root (it is also excluded from local
// discovery). An account without a known key (no identifier, unknown
// machine) is not sent.
func ChoicesBody(d *Detection, dc Decisions) map[string]map[string]string {
	out := map[string]map[string]string{"outils": {}, "racines": {}, "comptes": {}, "depots": {},
		"racines_confiance": {}}
	currentState := func(c bool) string {
		if c {
			return "confirme"
		}
		return "exclu"
	}
	for _, e := range d.Items {
		c := dc.IsChecked(e.ID)
		switch e.Kind {
		case KindTool:
			out["outils"][e.Key] = currentState(c)
		case KindRoot:
			out["racines"][e.Key] = currentState(c)
		case KindAccount:
			if e.Key != "" {
				out["comptes"][e.Key] = currentState(c)
			}
		case KindEnvironment:
			if c {
				out["racines"][e.Key] = "exclu"
			}
		case KindRepository:
			// B: only what changes Agora's state — ticked (unless it was by
			// its trusted root), or unticked while it was ticked; a never
			// ticked repository left as is stays without a box (a trusted
			// root will approve it).
			if c && !e.implicit {
				out["depots"][e.Key] = "confirme"
			} else if !c && e.Checked {
				out["depots"][e.Key] = "exclu"
			}
		case KindTrustedRoot:
			out["racines_confiance"][e.Key] = currentState(c)
		}
	}
	return out
}

// choicesRequest: ChoicesBody in the keys and values of the server.
func choicesRequest(body map[string]map[string]string) map[string]map[string]string {
	keys := map[string]string{"outils": "tools", "racines": "roots", "comptes": "tool_accounts",
		"depots": "repositories", "racines_confiance": "trusted_roots"}
	out := map[string]map[string]string{}
	for kind, states := range body {
		m := map[string]string{}
		for k, v := range states {
			m[k], _ = words.Wire(words.Inventory, v).(string)
		}
		out[keys[kind]] = m
	}
	return out
}

// -- text mode ------------------------------------------------------------

var titles = map[string]string{
	KindTool:   "Tools to connect",
	KindRoot:   "Folders where Agora looks for your projects",
	KindLegacy: "Legacy Agora installation (check to remove)",
}

// kindOrder: the kinds asked, on the page (its `ordre`) as in text. The others
// keep what detection proposed: they are set on the Machines screen.
var kindOrder = []string{KindTool, KindRoot, KindLegacy}

// List: the confirmation as text, numbered (1…n in the order of the
// elements), ticked according to `dc`.
func List(d *Detection, dc Decisions) string {
	var b strings.Builder
	if d.Enrolled {
		fmt.Fprintf(&b, "Machine: %s (already enrolled)\n", d.MachineName)
	} else {
		fmt.Fprintf(&b, "Machine: %s (name to enroll; \"name <other>\" to change; %s)\n", dc.MachineName, NameRule)
		if v := d.Verification; v != nil && v.Machine == dc.MachineName && v.refused() {
			fmt.Fprintf(&b, "  ! %s; \"name <other>\" to change\n", v.Message)
		} else if v != nil && v.Machine == dc.MachineName && v.Message != "" {
			fmt.Fprintf(&b, "  %s\n", v.Message)
		}
	}
	if len(d.KnownTools) > 0 {
		fmt.Fprintf(&b, "  ! no tool found; Agora connects %s: install one, it shows up in Agora within a minute\n", strings.Join(d.KnownTools, ", "))
	}
	for _, n := range d.Notes {
		fmt.Fprintf(&b, "  note : %s\n", n)
	}
	num := 0
	for _, g := range kindOrder {
		first := true
		for _, e := range d.Items {
			if e.Kind != g {
				continue
			}
			num++
			if first {
				fmt.Fprintf(&b, "\n%s\n", titles[g])
				first = false
			}
			c := " "
			if dc.IsChecked(e.ID) {
				c = "x"
			}
			fmt.Fprintf(&b, "  %2d [%s] %s", num, c, e.Label)
			if e.Detail != "" {
				fmt.Fprintf(&b, " — %s", strings.ReplaceAll(e.Detail, "\n", "\n         "))
			}
			b.WriteString("\n")
		}
	}
	if n := len(d.Approved); n > 0 {
		fmt.Fprintf(&b, "\n%d project(s) already approved in Claude Code will be approved in Agora too; you can remove them on the Machines screen:\n", n)
		for _, p := range d.Approved {
			fmt.Fprintf(&b, "  %s\n", p)
		}
	}
	b.WriteString("\nEverything else is set later in Agora, on the Machines screen.\n")
	return b.String()
}

// Order: the elements in the order of the numbered list.
func Order(d *Detection) []Item {
	var out []Item
	for _, g := range kindOrder {
		for _, e := range d.Items {
			if e.Kind == g {
				out = append(out, e)
			}
		}
	}
	return out
}

var reNumbers = regexp.MustCompile(`^[0-9 ,]+$`)

// reMachine: the name of a machine for Agora (the server's `RE_MACHINE`).
var reMachine = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidMachineName: reMachine, and not `agora` — `<name>@agora` is a human's
// address, no machine masks it (the server's `RE_MACHINE` refuses likewise).
func ValidMachineName(name string) bool { return reMachine.MatchString(name) && name != "agora" }

// NameRule: the naming rule, said next to the field.
const NameRule = "lowercase letters, digits and hyphens, at most 63 characters, no leading hyphen, not \"agora\""

// Prompt: applies a line typed in text mode. Returns done=true on an empty
// line (validate). Otherwise: "name <x>" (or "nom <x>") changes the machine name; numbers
// (separated by spaces or commas) toggle these lines (ticked ↔ unticked). An
// unreadable entry returns an error and changes nothing.
func Prompt(d *Detection, dc Decisions, line string) (Decisions, bool, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return dc, true, nil
	}
	if strings.HasPrefix(line, "name ") || strings.HasPrefix(line, "nom ") {
		if d.Enrolled {
			return dc, false, fmt.Errorf("machine is already enrolled as %s", d.MachineName)
		}
		name := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "name "), "nom "))
		if !ValidMachineName(name) {
			return dc, false, fmt.Errorf("invalid name: %q (%s)", name, NameRule)
		}
		out := copyFile(dc)
		out.MachineName = name
		return out, false, nil
	}
	if !reNumbers.MatchString(line) {
		return dc, false, fmt.Errorf("unreadable input: numbers, \"name <x>\", or Enter to confirm")
	}
	order := Order(d)
	out := copyFile(dc)
	seenSet := map[int]bool{}
	for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' }) {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 || n > len(order) {
			return dc, false, fmt.Errorf("number out of range: %s (1 to %d)", field, len(order))
		}
		if seenSet[n] {
			continue
		}
		seenSet[n] = true
		id := order[n-1].ID
		out.Checked[id] = !out.Checked[id]
	}
	return out, false, nil
}

func copyFile(dc Decisions) Decisions {
	out := Decisions{MachineName: dc.MachineName, Checked: map[string]bool{}}
	for k, v := range dc.Checked {
		out.Checked[k] = v
	}
	return out
}

// Summarize: one line per decision that departs from detection (for the log and
// the summary).
func Summarize(d *Detection, dc Decisions) []string {
	var out []string
	for _, e := range d.Items {
		if dc.IsChecked(e.ID) != e.Checked {
			currentState := "unchecked"
			if dc.IsChecked(e.ID) {
				currentState = "checked"
			}
			out = append(out, fmt.Sprintf("%s : %s", e.Label, currentState))
		}
	}
	sort.Strings(out)
	return out
}
