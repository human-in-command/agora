//go:build !windows

package machine

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// Expected values recorded once with agora_machine.py.

func TestNameLikePython(t *testing.T) {
	got := Name([]string{"/a/x", "/b/x", "/c/b/x", "/d/.cache", "/e/é té", "/f/-x-", "/"}, map[string]bool{"x-2": true})
	want := []Pair{{"x", "/a/x"}, {"b-x", "/b/x"}, {"x-3", "/c/b/x"}, {"cache", "/d/.cache"}, {"t", "/e/é té"},
		{"f-x", "/f/-x-"}, {"racine", "/"}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d : %v, attendu %v", i, got[i], want[i])
		}
	}
}

func TestFnmatchLikePython(t *testing.T) {
	cases := []struct {
		name, pattern string
		ok            bool
	}{{"node_modules", "node_*", true}, {"a.b", "*.b", true}, {"ab", "a?", true}, {"x", "[!a]", true},
		{"a", "[!a]", false}, {"b", "[ab]", true}, {"[", "[", true}, {`a\b`, `a\b`, true}, {"abc", "a", false}}
	for _, c := range cases {
		if Fnmatch(c.name, c.pattern) != c.ok {
			t.Errorf("%q %q", c.name, c.pattern)
		}
	}
}

func TestRealPathAndDiscovery(t *testing.T) {
	d := RealPath(t.TempDir())
	for _, p := range []string{"projets/a/.git", "projets/b/sous", "projets/node_modules/c/.git", "projets/.cache/d/.git",
		"projets/b/sous/e/.git", "loin/f/.git"} {
		if err := os.MkdirAll(filepath.Join(d, p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// a worktree (.git file) does not count as a repository
	os.MkdirAll(filepath.Join(d, "projets/wt"), 0o700)
	os.WriteFile(filepath.Join(d, "projets/wt/.git"), []byte("gitdir: x"), 0o600)
	// a link to the outside
	os.Symlink(filepath.Join(d, "loin"), filepath.Join(d, "projets/lien"))
	if got := RealPath(filepath.Join(d, "projets/lien/f")); got != filepath.Join(d, "loin/f") {
		t.Errorf("lien : %s", got)
	}
	if got := RealPath(filepath.Join(d, "projets/absent/../a/x")); got != filepath.Join(d, "projets/a/x") {
		t.Errorf("non strict : %s", got)
	}
	conf, _ := pyjson.Load([]byte(`{"decouverte": {"racines": ["` + filepath.Join(d, "projets") + `", "/n/existe/pas"], "profondeur": "3"}}`))
	r := DiscoveryConf(pyjson.Obj(conf))
	if r == nil || len(r.Roots) != 1 || r.Depth != 3 || r.DefaultRoots || r.EveryS != 60 || !r.Sessions {
		t.Fatalf("%+v", r)
	}
	repos := FindRepositories(r, nil)
	want := []string{filepath.Join(d, "projets/a"), filepath.Join(d, "projets/b/sous/e")}
	if len(repos) != 2 || repos[0] != want[0] || repos[1] != want[1] {
		t.Errorf("dépôts : %v", repos)
	}
	if GitNature(filepath.Join(d, "projets/wt")) != "worktree" {
		t.Error("worktree")
	}
	if _, ok := AllowedPath(filepath.Join(d, "projets/lien/f"), r); ok {
		t.Error("un lien qui sort des racines n'est pas permis")
	}
	if _, ok := AllowedPath(filepath.Join(d, "projets/node_modules/c"), r); ok {
		t.Error("un dossier exclu n'est pas permis")
	}
	if p, ok := AllowedPath(filepath.Join(d, "projets/b/../a"), r); !ok || p != filepath.Join(d, "projets/a") {
		t.Errorf("%s %v", p, ok)
	}
	lines := Discover(r, []string{filepath.Join(d, "projets/b/sous/e/x"), filepath.Join(d, "loin/f")},
		[]Pair{{"conf", filepath.Join(d, "projets/a")}}, nil)
	// the missing session folder gives nothing (depot_de: not a folder); `a`
	// is already taken by the configuration
	if len(lines) != 3 || lines[0].Source != "configuration" || lines[1].Name != "f" || lines[1].Source != "session" ||
		lines[2].Name != "e" || lines[2].Source != "racine" {
		t.Errorf("%+v", lines)
	}
	l, err := ListDir(filepath.Join(d, "projets"), r, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if n := len(l.Entries); n != 3 { // a, b, wt (not .cache, node_modules, link)
		t.Errorf("%d entrées : %+v", n, l)
	}
	if _, err := ListDir("/etc", r, nil); err == nil {
		t.Error("hors racines : refus attendu")
	}
	if DiscoveryConf(pyjson.Obj(mustCharger(`{"decouverte": false}`))) != nil {
		t.Error("decouverte false")
	}
}

func mustCharger(s string) any { v, _ := pyjson.Load([]byte(s)); return v }

func TestExclusiveLock(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	m := LocalePath()
	p := filepath.Join(t.TempDir(), "x", "v.lock")
	v1, err := m.Lock(p)
	if err != nil || v1 == nil {
		t.Fatalf("%v %v", v1, err)
	}
	if !LockHeld(p) {
		t.Error("sonde : tenu")
	}
	if v2, err := m.Lock(p); v2 != nil || err != nil {
		t.Errorf("second détenteur : %v %v", v2, err)
	}
	v1.Release()
	if LockHeld(p) {
		t.Error("sonde : libre")
	}
	if v3, _ := m.Lock(p); v3 == nil {
		t.Error("repris après libération")
	}
	var _ contract.Lock = v1
}
