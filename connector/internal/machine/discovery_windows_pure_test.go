package machine

// Repository discovery on Windows, on a fake disk (no access to the real
// disk, no git): compiled and tested everywhere.

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const testProfile = `C:\Users\clara`

func TestWindowsPathThreeSpellings(t *testing.T) {
	for _, p := range []string{`C:\Sources\acme\coher`, `C:/Sources/acme/coher`, `/c/Sources/acme/coher`,
		`/c:/Sources/acme/coher`, `c:\Sources\acme\coher\`, `C:\Sources\\acme\.\coher`} {
		if c := WindowsPath(p); c != `C:\Sources\acme\coher` {
			t.Errorf("%q : %q", p, c)
		}
	}
	if WindowsKey(`C:\sources\ACME\Coher`) != WindowsKey(`/c/Sources/acme/coher`) {
		t.Error("la clé tient compte de la casse")
	}
	if WindowsPath(`C:\Sources\Agregio\Scale Vpp\dispatch`) != `C:\Sources\Agregio\Scale Vpp\dispatch` {
		t.Error("l'écriture d'origine (casse, espaces) n'est pas gardée")
	}
	for p, expected := range map[string]string{`C:\`: `C:\`, `c:/`: `C:\`, `/d`: `D:\`, `/e/`: `E:\`, `C:`: ""} {
		if c := WindowsPath(p); c != expected {
			t.Errorf("%q : %q, attendu %q", p, c, expected)
		}
	}
	for _, p := range []string{"", "relatif", `relatif\a`, `C:relatif`, `\\serveur\partage`, `//serveur/partage`,
		`\\?\C:\a`, `/home/clara`, `/cc/x`, `C:\a\..\b`, "C:\\a\x00b", `1:\a`} {
		if c := WindowsPath(p); c != "" {
			t.Errorf("%q accepté : %q", p, c)
		}
	}
}

func TestUnderWindowsRoot(t *testing.T) {
	roots := []string{testProfile, `C:\Sources`, `D:\`}
	for path, expected := range map[string]string{
		`C:\Sources\acme\coher`: `C:\Sources`, `c:/sources`: `C:\Sources`, `C:\Users\Clara\x`: testProfile,
		`D:\a\b`: `D:\`, `C:\Sources2\x`: "", `E:\Sources`: "", `C:\Users`: ""} {
		r, ok := UnderWindowsRoot(path, roots)
		if r != expected || ok != (expected != "") {
			t.Errorf("%q : %q %v, attendu %q", path, r, ok, expected)
		}
	}
}

func testRules() *contract.Rules {
	return WindowsDiscoveryConf(pyjson.New(), testEnv(nil))
}

func testEnv(exists map[string]bool) WindowsEnv {
	return WindowsEnv{
		Profile: testProfile,
		Drive:   "C:",
		Exists: func(p string) bool {
			if exists == nil {
				return true
			}
			return exists[WindowsKey(p)]
		},
		Cloud: func(p string) bool { return strings.HasPrefix(WindowsKey(p), `g:`) },
		Env: func(n string) string {
			if n == "OneDrive" {
				return testProfile + `\OneDrive`
			}
			return ""
		},
	}
}

func TestIsExcludedWindows(t *testing.T) {
	r := testRules()
	for path, expected := range map[string]bool{
		testProfile + `\AppData`: true, testProfile + `\Node_Modules`: true, testProfile + `\.cache`: true,
		testProfile + `\Scoop\apps`: true, testProfile + `\scoop`: true, testProfile + `\.cargo`: true,
		testProfile + `\go\pkg\mod`: true, testProfile + `\OneDrive\x`: true, testProfile + `\OneDrive - Acme`: true,
		`C:\Sources\$RECYCLE.BIN`: true, `D:\System Volume Information`: true, `C:\Sources\a\.venv`: true,
		testProfile + `\Desktop`: false, testProfile + `\go\src`: false, `C:\Sources\acme\knowledge base`: false,
		testProfile + `\scoopy`: false} {
		if IsExcludedWindows(path, r, r.Hidden, testProfile) != expected {
			t.Errorf("%q : attendu %v", path, expected)
		}
	}
}

func TestWindowsDiscoveryConfDefaults(t *testing.T) {
	r := testRules()
	if !reflect.DeepEqual(r.Roots, []string{testProfile, `C:\Sources`}) || !r.DefaultRoots {
		t.Fatalf("racines : %v", r.Roots)
	}
	if r.Depth != WindowsDepth || r.Sessions || r.EveryS != DiscoveryS {
		t.Errorf("profondeur %d, sessions %v, période %v", r.Depth, r.Sessions, r.EveryS)
	}
	if !contract.Contains(r.Exclusions, testProfile+`\OneDrive`) || !contract.Contains(r.Exclusions, "node_modules") {
		t.Errorf("exclusions : %v", r.Exclusions)
	}
	// C:\Sources missing: the profile alone.
	r = WindowsDiscoveryConf(pyjson.New(), testEnv(map[string]bool{WindowsKey(testProfile): true}))
	if !reflect.DeepEqual(r.Roots, []string{testProfile}) {
		t.Errorf("sans C:\\Sources : %v", r.Roots)
	}
	if WindowsDiscoveryConf(pyjson.O("decouverte", false), testEnv(nil)) != nil {
		t.Error(`"decouverte": false`)
	}
}

func TestWindowsDiscoveryConfExtraRoots(t *testing.T) {
	conf := pyjson.O("decouverte", pyjson.O("racines", []any{`D:\`, "E:/", `G:\`, `c:\sources`, "relatif", `~\Projets`},
		"profondeur", json.Number("3")))
	r := WindowsDiscoveryConf(conf, testEnv(nil))
	expected := []string{testProfile, `C:\Sources`, `D:\`, `E:\`, testProfile + `\Projets`}
	if !reflect.DeepEqual(r.Roots, expected) || r.DefaultRoots || r.Depth != 3 {
		t.Errorf("racines %v (défaut %v), profondeur %d", r.Roots, r.DefaultRoots, r.Depth)
	}
}

// fakeDisk: Windows paths; `.git/`: a .git folder, `.git`: a file
// (worktree), `@` at the end: a reparse point (junction, link).
type fakeDisk struct {
	entries map[string][]WindowsEntry
	git     map[string][2]string
	calls   []string
}

func newDisk(paths ...string) *fakeDisk {
	d := &fakeDisk{entries: map[string][]WindowsEntry{}, git: map[string][2]string{}}
	seenSet := map[string]bool{}
	for _, c := range paths {
		reparse := strings.HasSuffix(c, "@")
		c = strings.TrimSuffix(c, "@")
		file := strings.HasSuffix(c, `\.git`)
		c = strings.TrimSuffix(c, `\`)
		parts := strings.Split(c, `\`)
		for i := 1; i < len(parts); i++ {
			parent, name := strings.Join(parts[:i], `\`), parts[i]
			if i == 1 {
				parent += `\`
			}
			key := WindowsKey(parent) + "|" + strings.ToLower(name)
			if seenSet[key] {
				continue
			}
			seenSet[key] = true
			last := i == len(parts)-1
			e := WindowsEntry{Name: name, Folder: !(last && file), Reparse: last && reparse}
			d.entries[WindowsKey(parent)] = append(d.entries[WindowsKey(parent)], e)
		}
	}
	return d
}

func (d *fakeDisk) disk() WindowsDisk {
	return WindowsDisk{
		Read: func(p string) ([]WindowsEntry, error) {
			e, ok := d.entries[WindowsKey(p)]
			if !ok {
				return nil, errors.New("absent")
			}
			return e, nil
		},
		Git: func(p string) (string, string, error) {
			d.calls = append(d.calls, p)
			g, ok := d.git[WindowsKey(p)]
			if !ok {
				return "", "", errors.New("fatal: not a git repository")
			}
			return g[0], g[1], nil
		},
	}
}

func (d *fakeDisk) repo(path string) {
	d.git[WindowsKey(path)] = [2]string{strings.ReplaceAll(path, `\`, "/"), ".git"}
}

func alien() *fakeDisk {
	d := newDisk(
		testProfile+`\alien-control\.git\`,
		testProfile+`\Desktop\Travel Planificator\common\flights-mcp-server\.git\`,
		testProfile+`\AppData\Local\x\.git\`,
		testProfile+`\scoop\buckets\main\.git\`,
		testProfile+`\OneDrive\proj\.git\`,
		testProfile+`\Lien@`,
		testProfile+`\.cache\y\.git\`,
		testProfile+`\node_modules\z\.git\`,
		`C:\Sources\acme\coher\.git\`,
		`C:\Sources\acme\coher\sous\.git\`,
		`C:\Sources\acme\knowledge base\.git\`,
		`C:\Sources\acme\source_matrix\.git\`,
		`C:\Sources\acme\source_matrix_main\.git`,
		`C:\Sources\Agregio\Scale Vpp\dispatch\.git\`,
		`C:\Sources\Loudsi\ControlWindows\src\`,
		`C:\Sources\perso\coher\.git\`,
		`C:\Sources\casse\.git\`,
		`C:\Sources\p1\p2\p3\p4\p5\a6\.git\`,
		`C:\Sources\q1\q2\q3\q4\q5\q6\b7\.git\`,
	)
	d.entries[WindowsKey(testProfile+`\Lien`)] = []WindowsEntry{{Name: "proj", Folder: true}}
	d.entries[WindowsKey(testProfile+`\Lien\proj`)] = []WindowsEntry{{Name: ".git", Folder: true}}
	for _, c := range []string{testProfile + `\alien-control`, testProfile + `\Desktop\Travel Planificator\common\flights-mcp-server`,
		`C:\Sources\acme\coher`, `C:\Sources\acme\knowledge base`, `C:\Sources\acme\source_matrix`,
		`C:\Sources\Agregio\Scale Vpp\dispatch`, `C:\Sources\perso\coher`, `C:\Sources\p1\p2\p3\p4\p5\a6`,
		testProfile + `\AppData\Local\x`, testProfile + `\scoop\buckets\main`} {
		d.repo(c)
	}
	d.git[WindowsKey(`C:\Sources\acme\source_matrix_main`)] = [2]string{"C:/Sources/acme/source_matrix_main",
		"C:/Sources/acme/source_matrix/.git"}
	return d
}

func TestFindWindowsRepositoriesAlien(t *testing.T) {
	d := alien()
	var journal []string
	got := FindWindowsRepositories(testRules(), testProfile, d.disk(), func(s string) { journal = append(journal, s) })
	expected := []WindowsRepository{
		{`C:\Sources\acme\coher`, ""},
		{`C:\Sources\acme\knowledge base`, ""},
		{`C:\Sources\acme\source_matrix`, ""},
		{`C:\Sources\acme\source_matrix_main`, `C:\Sources\acme\source_matrix`},
		{`C:\Sources\Agregio\Scale Vpp\dispatch`, ""},
		{`C:\Sources\p1\p2\p3\p4\p5\a6`, ""},
		{`C:\Sources\perso\coher`, ""},
		{testProfile + `\alien-control`, ""},
		{testProfile + `\Desktop\Travel Planificator\common\flights-mcp-server`, ""},
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("trouvés :\n%v\nattendu :\n%v", got, expected)
	}
	// Paths with spaces reach git whole; never git in a found repository nor
	// under a pruned folder.
	if !contract.Contains(d.calls, `C:\Sources\acme\knowledge base`) {
		t.Errorf("appels git : %v", d.calls)
	}
	for _, a := range d.calls {
		if strings.Contains(a, `coher\sous`) || strings.Contains(a, "AppData") || strings.Contains(a, "scoop") {
			t.Errorf("git appelé dans %q", a)
		}
	}
	if len(journal) != 1 || !strings.Contains(journal[0], `C:\Sources\casse`) {
		t.Errorf("journal : %v", journal)
	}
}

func TestFindWindowsRepositoriesWithoutGit(t *testing.T) {
	d := alien()
	disk := d.disk()
	disk.Git = nil
	got := FindWindowsRepositories(testRules(), testProfile, disk, nil)
	var paths []string
	for _, x := range got {
		paths = append(paths, x.Path)
		if x.Main != "" {
			t.Errorf("principal sans git : %v", x)
		}
	}
	if !contract.Contains(paths, `C:\Sources\casse`) || !contract.Contains(paths, `C:\Sources\acme\source_matrix_main`) {
		t.Errorf("sans git, chaque .git compte : %v", paths)
	}
}

func TestWindowsGitArguments(t *testing.T) {
	a := WindowsGitArguments(`C:\Sources\Agregio\Scale Vpp\dispatch`)
	if !reflect.DeepEqual(a, []string{"-C", `C:\Sources\Agregio\Scale Vpp\dispatch`, "rev-parse", "--show-toplevel",
		"--git-common-dir"}) {
		t.Errorf("%q", a)
	}
}

func TestDiscoverWindowsNamesAndConfig(t *testing.T) {
	d := alien()
	explicitList := []Pair{{"mien", `c:/sources/acme/coher`}, {"absent", `C:\Nulle\Part`}}
	resolve := func(p string) (string, bool) {
		c := WindowsPath(p)
		return c, c != "" && !strings.Contains(c, "Nulle")
	}
	var journal []string
	lines := DiscoverWindows(testRules(), testProfile, d.disk(), explicitList, resolve,
		func(s string) { journal = append(journal, s) })
	names := map[string]string{}
	for _, l := range lines {
		names[l.Name] = l.Path + " (" + l.Source + ")"
	}
	expected := map[string]string{
		"mien":               `C:\sources\acme\coher (configuration)`,
		"dispatch":           `C:\Sources\Agregio\Scale Vpp\dispatch (racine)`,
		"coher":              `C:\Sources\perso\coher (racine)`,
		"knowledge-base":     `C:\Sources\acme\knowledge base (racine)`,
		"source_matrix":      `C:\Sources\acme\source_matrix (racine)`,
		"source_matrix_main": `C:\Sources\acme\source_matrix_main (racine)`,
		"a6":                 `C:\Sources\p1\p2\p3\p4\p5\a6 (racine)`,
		"alien-control":      testProfile + `\alien-control (racine)`,
		"flights-mcp-server": testProfile + `\Desktop\Travel Planificator\common\flights-mcp-server (racine)`,
	}
	if !reflect.DeepEqual(names, expected) {
		var l []string
		for k, v := range names {
			l = append(l, k+" = "+v)
		}
		sort.Strings(l)
		t.Fatalf("noms :\n%s", strings.Join(l, "\n"))
	}
	if !contract.Contains(journal, `decouverte : worktree C:\Sources\acme\source_matrix_main rattache a C:\Sources\acme\source_matrix`) {
		t.Errorf("journal : %v", journal)
	}
}

func TestDiscoverWindowsDuplicateParentName(t *testing.T) {
	d := newDisk(`C:\Sources\acme\coher\.git\`, `C:\Sources\perso\coher\.git\`)
	d.repo(`C:\Sources\acme\coher`)
	d.repo(`C:\Sources\perso\coher`)
	lines := DiscoverWindows(testRules(), testProfile, d.disk(), nil, nil, nil)
	if len(lines) != 2 || lines[0].Name != "coher" || lines[1].Name != "perso-coher" {
		t.Errorf("%v", lines)
	}
}

func TestCloudVolume(t *testing.T) {
	for name, expected := range map[string]bool{"Google Drive": true, "OneDrive - Acme": true, "Dropbox": true,
		"iCloud Drive": true, "OS": false, "DATA": false, "Fanxiang": false, "": false} {
		if CloudVolume(name) != expected {
			t.Errorf("%q : attendu %v", name, expected)
		}
	}
}
