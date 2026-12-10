package installation

// Detection, read only: the tools (through their adapter), the roots and
// their repositories (discovery), the accounts (providers), the environments
// to exclude (Docker).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
)

var reNonMachineChars = regexp.MustCompile(`[^a-z0-9-]`)

// DefaultName: `hostname -s` in lowercase, like `agora-enroll`.
func DefaultName() string {
	h, _ := os.Hostname()
	h = strings.ToLower(strings.SplitN(h, ".", 2)[0])
	h = strings.Trim(reNonMachineChars.ReplaceAllString(h, "-"), "-")
	if len(h) > 63 {
		h = h[:63]
	}
	if h == "" {
		return "machine"
	}
	return h
}

// Context: what detection already knows.
type Context struct {
	Conf        *pyjson.Object // local configuration (config.json)
	MachineName string         // proposed (not enrolled) or known (enrolled)
	Enrolled    bool
	Choices     connector.Choices // those of Agora (--revoir); nil otherwise
	// LegacyInstall: where to look for the old installation; nil: not looked for.
	LegacyInstall *LegacyEnv
}

func toolLabel(o contract.Tool) string {
	if l, ok := o.(interface{ Label() string }); ok {
		return l.Label()
	}
	return o.Name()
}

// Detect: the list to confirm, all pre-ticked (except what Agora has
// already excluded, with --revoir). `m`: the machine, injected.
func Detect(ctx Context, m contract.Machine) *Detection {
	d := &Detection{MachineName: ctx.MachineName, Enrolled: ctx.Enrolled}
	checked := func(kind, key string) bool {
		return ctx.Choices == nil || connector.ChosenState(ctx.Choices, kind, key) != "exclu"
	}
	conf := ctx.Conf
	if conf == nil {
		conf = pyjson.New()
	}
	c := connector.New(conf, "", m, silent)
	c.Detect()
	inst := c.Installations()
	for _, o := range c.Tools {
		i := inst[o.Name()]
		if i == nil {
			continue
		}
		lib := toolLabel(o)
		if i.Version != "" {
			lib += " " + i.Version
		}
		d.Items = append(d.Items, Item{ID: "outil:" + o.Name(), Kind: KindTool, Key: o.Name(),
			Label: lib, Detail: i.Binary, Checked: checked("outils", o.Name())})
		if d.binaries == nil {
			d.binaries = map[string]string{}
		}
		d.binaries[o.Name()] = i.Binary
	}
	if !foundTool(d) {
		d.KnownTools = knownTools(c.Tools)
	}
	rules := c.RawRules()
	var roots, allRepos []string
	if rules != nil {
		roots = rules.Roots
		for n, r := range rules.Roots {
			sub := *rules
			sub.Roots = []string{r}
			repos := machine.FindRepositories(&sub, nil)
			allRepos = append(allRepos, repos...)
			d.Items = append(d.Items, Item{ID: fmt.Sprintf("racine:%d", n), Kind: KindRoot, Key: r,
				Label: r, Detail: summarizeRepositories(r, repos), Checked: checked("racines", r)})
		}
	}
	// One checkbox per repository, if a detected tool only spawns in a
	// ticked repository (claude-code, cursor-agent).
	approval, claudeTrust := false, func(string) bool { return false }
	for _, o := range c.Tools {
		if inst[o.Name()] == nil {
			continue
		}
		if _, ok := o.(contract.RepositoryApproval); ok {
			approval = true
		}
		if j, ok := o.(interface{ ClaudeTrust() func(string) bool }); ok {
			claudeTrust = j.ClaudeTrust()
		}
	}
	if approval {
		d.Items = append(d.Items, RootTrustItems(roots, ctx.Choices)...)
		repos := RepositoryItems(allRepos, ctx.Choices, claudeTrust)
		d.Items = append(d.Items, repos...)
		d.Approved = newlyApproved(repos)
	}
	for n, cpt := range c.DetectedAccounts(ctx.MachineName) {
		lib := cpt.ProviderLabel + " — " + cpt.Label
		d.Items = append(d.Items, Item{ID: fmt.Sprintf("compte:%d", n), Kind: KindAccount, Key: cpt.Key,
			Label: lib, Detail: cpt.Mask, Checked: cpt.Key == "" || checked("comptes", cpt.Key)})
	}
	for n, e := range dockerEnvironments(roots) {
		d.Items = append(d.Items, Item{ID: fmt.Sprintf("env:%d", n), Kind: KindEnvironment, Key: e[0],
			Label: e[0], Detail: e[1],
			// put back by its owner (--revoir): not left out again
			Checked: connector.ChosenState(ctx.Choices, "racines", e[0]) != "confirme"})
	}
	if machine.Exists("/.dockerenv") {
		d.Notes = append(d.Notes, "this machine is running inside a Docker container (/.dockerenv)")
	}
	if ctx.LegacyInstall != nil {
		AddOldInstall(d, DetectLegacyInstall(ctx.LegacyInstall))
	}
	return d
}

func foundTool(d *Detection) bool {
	for _, e := range d.Items {
		if e.Kind == KindTool {
			return true
		}
	}
	return false
}

// knownTools: the names of the tools Agora connects, without what tells two
// forms of a same tool apart ("Cursor (IDE)"), each once. Claude's application
// is left out: Agora sees it, but no session of it.
func knownTools(tools []contract.Tool) []string {
	var out []string
	seen := map[string]bool{}
	for _, o := range tools {
		if o.Name() == claude.DesktopTool {
			continue
		}
		name, _, _ := strings.Cut(toolLabel(o), " (")
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// AddOldInstall: the elements of the old installation, never ticked
// (`ancien:<i>`), and what is kept as notes.
func AddOldInstall(d *Detection, a *LegacyInstall) {
	d.legacy = a
	for i, x := range a.Items {
		d.Items = append(d.Items, Item{ID: fmt.Sprintf("ancien:%d", i), Kind: KindLegacy,
			Label: x.Label, Detail: x.Detail})
	}
	d.Notes = append(d.Notes, a.Notes...)
}

// RootTrustItems (B): the "trust new repositories" option of each
// root, ticked only if Agora has it (--revoir).
func RootTrustItems(roots []string, choices connector.Choices) []Item {
	var out []Item
	for n, r := range roots {
		out = append(out, Item{ID: fmt.Sprintf("racine_confiance:%d", n), Kind: KindTrustedRoot, Key: r,
			Label: r, Checked: connector.ChosenState(choices, "racines_confiance", r) == "confirme"})
	}
	return out
}

// RepositoryItems: one checkbox per repository (without duplicate, by key),
// ticked according to Agora's box if it exists (--revoir), otherwise if
// Claude Code already trusts the repository (`claudeTrust`, its own
// file, only read), otherwise if a trusted root of Agora approves it (B,
// implicit); any other repository waits for the box.
func RepositoryItems(repos []string, choices connector.Choices, claudeTrust func(string) bool) []Item {
	var out []Item
	seenSet := map[string]bool{}
	for _, p := range repos {
		key := machine.RepositoryKey(p)
		if key == "" || seenSet[key] {
			continue
		}
		seenSet[key] = true
		claude := claudeTrust != nil && claudeTrust(p)
		checked := claude
		if e := connector.ChosenState(choices, "depots", key); e != "detecte" {
			checked = e == "confirme"
		}
		detail, implicit := "", false
		trusted := claude && connector.ChosenState(choices, "depots", key) == "detecte"
		if claude {
			detail = "already trusted by Claude Code"
		}
		if e := connector.ChosenState(choices, "depots", key); e == "detecte" && !claude {
			if r, ok := machine.UnderRepositoryRoot(key, connector.TrustedRoots(choices)); ok {
				checked, implicit = true, true
				detail = "approved via new-project trust on " + r
			}
		}
		out = append(out, Item{ID: fmt.Sprintf("depot:%d", len(out)), Kind: KindRepository, Key: key,
			Label: p, Detail: detail, Checked: checked, implicit: implicit, trusted: trusted})
	}
	return out
}

// newlyApproved: the repositories that only Claude Code's trust approves, by path.
func newlyApproved(items []Item) []string {
	var out []string
	for _, e := range items {
		if e.trusted {
			out = append(out, e.Label)
		}
	}
	return out
}

func summarizeRepositories(root string, repos []string) string {
	if len(repos) == 0 {
		return "no git project found"
	}
	var names []string
	for _, p := range repos {
		r := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(p, root), "/"), `\`)
		if r == "" {
			r = filepath.Base(p)
		}
		names = append(names, r)
	}
	if len(names) > 6 {
		names = append(names[:6], "…")
	}
	return fmt.Sprintf("%d project(s): %s", len(repos), strings.Join(names, ", "))
}

// dockerEnvironments: [path, why] of the Docker folders located under a
// root (elsewhere, discovery does not go down there): Docker data without
// privilege, and folders mounted in a running container.
func dockerEnvironments(roots []string) [][2]string {
	var out [][2]string
	seenSet := map[string]bool{}
	add := func(p, why string) {
		p = machine.RealPath(p)
		if seenSet[p] || p == "/" {
			return
		}
		if _, ok := machine.UnderRoot(p, roots); !ok {
			return
		}
		for _, r := range roots {
			if p == r {
				return // a whole root: it is to be unticked among the roots
			}
		}
		seenSet[p] = true
		out = append(out, [2]string{p, why})
	}
	for _, p := range []string{filepath.Join(home(), ".local", "share", "docker"), "/var/lib/docker"} {
		if isDir(p) {
			add(p, "Docker data")
		}
	}
	for _, m := range dockerMounts() {
		add(m[0], "mounted in container "+m[1])
	}
	return out
}

// dockerMounts: [source, container] of the mounts of the running
// containers (read only, 5 s at most; nothing if docker is missing or
// refuses).
func dockerMounts() [][2]string {
	exe, err := exec.LookPath("docker")
	if err != nil || config.Read().NoDocker {
		return nil
	}
	ctx, end := context.WithTimeout(context.Background(), 5*time.Second)
	defer end()
	ids, err := exec.CommandContext(ctx, exe, "ps", "-q").Output()
	if err != nil || len(strings.Fields(string(ids))) == 0 {
		return nil
	}
	args := append([]string{"inspect", "--format", `{{.Name}}{{range .Mounts}} {{.Source}}{{end}}`}, strings.Fields(string(ids))...)
	raw, err := exec.CommandContext(ctx, exe, args...).Output()
	if err != nil {
		return nil
	}
	var out [][2]string
	for _, l := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		for _, s := range fields[1:] {
			if strings.HasPrefix(s, "/") {
				out = append(out, [2]string{s, strings.TrimPrefix(fields[0], "/")})
			}
		}
	}
	return out
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }
