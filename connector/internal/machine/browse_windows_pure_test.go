package machine

// The folder browser on Windows, on the fake disk of discovery (alien(),
// discovery_windows_pure_test.go): compiled and tested everywhere.

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"agora/connector/internal/contract"
)

// browseDisk: the fake disk, with Stat drawn from what Read lists.
func browseDisk(d *fakeDisk) WindowsDisk {
	disk := d.disk()
	disk.Git = nil
	disk.Stat = func(p string) (WindowsEntry, error) {
		c := WindowsPath(p)
		readList, err := disk.Read(windowsDir(c))
		if err != nil {
			return WindowsEntry{}, err
		}
		if e, ok := namedEntry(readList, windowsBase(c)); ok {
			return e, nil
		}
		return WindowsEntry{}, errors.New("absent")
	}
	return disk
}

func listUnder(t *testing.T, path string, approved func(string) bool) *contract.Tree {
	t.Helper()
	a, err := ListWindowsDir(path, testRules(), testProfile, browseDisk(alien()), approved)
	if err != nil {
		t.Fatalf("%q : %v", path, err)
	}
	return a
}

func names(a *contract.Tree) []string {
	out := []string{}
	for _, e := range a.Entries {
		n := e.Name
		if e.Repository {
			n += " (dépôt)"
		}
		out = append(out, n)
	}
	return out
}

func TestBrowseWindowsRoots(t *testing.T) {
	a := listUnder(t, "", nil)
	if a.Path != "" || a.Parent != "" || a.Repository || a.Truncate {
		t.Errorf("arbre des racines : %+v", a)
	}
	if !reflect.DeepEqual(names(a), []string{testProfile, `C:\Sources`}) {
		t.Errorf("racines : %v", names(a))
	}
}

func TestBrowseWindowsLettersCaseSeparators(t *testing.T) {
	for _, path := range []string{`C:\Sources\acme`, `c:/sources/ACME`, `/c/Sources/acme/`, `/c:/Sources/acme`,
		`C:\Sources\\acme\.`} {
		a := listUnder(t, path, nil)
		if a.Path != `C:\Sources\acme` || a.Parent != `C:\Sources` || a.Repository {
			t.Errorf("%q : chemin %q, parent %q, dépôt %v", path, a.Path, a.Parent, a.Repository)
		}
		expected := []string{"coher (dépôt)", "knowledge base (dépôt)", "source_matrix (dépôt)", "source_matrix_main"}
		if !reflect.DeepEqual(names(a), expected) {
			t.Errorf("%q : %v", path, names(a))
		}
		if e := a.Entries[1]; e.Path != `C:\Sources\acme\knowledge base` || e.WithToApprove {
			t.Errorf("%q : entrée %+v", path, e)
		}
	}
	// The root itself: no parent; a repository: Repository.
	if a := listUnder(t, `c:\SOURCES`, nil); a.Path != `C:\Sources` || a.Parent != "" {
		t.Errorf("racine : %q, parent %q", a.Path, a.Parent)
	}
	if a := listUnder(t, `C:\Sources\acme\coher`, nil); !a.Repository || !reflect.DeepEqual(names(a), []string{"sous (dépôt)"}) {
		t.Errorf("dépôt : %v %v", a.Repository, names(a))
	}
}

func TestBrowseWindowsPruningAndReparse(t *testing.T) {
	a := listUnder(t, testProfile, nil)
	// AppData, scoop, OneDrive, .cache, node_modules pruned; Lien (junction)
	// never listed.
	if expected := []string{"alien-control (dépôt)", "Desktop"}; !reflect.DeepEqual(names(a), expected) {
		t.Errorf("profil : %v", names(a))
	}
	// A `.git` file (worktree) is not a "depot" repository.
	if a := listUnder(t, `C:\Sources\acme`, nil); a.Entries[3].Repository {
		t.Error("source_matrix_main (worktree) dit dépôt")
	}
}

func TestBrowseWindowsRefusal(t *testing.T) {
	d := browseDisk(alien())
	for _, path := range []string{
		`\\serveur\partage`, `//serveur/partage`, `\\?\C:\Sources`, `C:\Sources\..\Windows`, "relatif", `C:Sources`,
		`C:\Windows`, `C:\Sources2`, `D:\Sources`, `C:\Users`,
		testProfile + `\AppData`, testProfile + `\AppData\Local\x`, testProfile + `\scoop\buckets`,
		testProfile + `\OneDrive\proj`, testProfile + `\.cache`, testProfile + `\node_modules`,
		testProfile + `\Lien`, testProfile + `\lien\proj`,
		testProfile + `\APPDAT~1`, testProfile + `\AppData.`, testProfile + `\AppData `, testProfile + `\Desktop:flux`,
		testProfile + `\Absent`, `C:\Sources\acme\source_matrix_main\.git`,
	} {
		a, err := ListWindowsDir(path, testRules(), testProfile, d, nil)
		var refusal *contract.Refusal
		if !errors.As(err, &refusal) || a != nil {
			t.Errorf("%q accepté : %+v, %v", path, a, err)
		}
	}
}

func TestBrowseWindowsApproval(t *testing.T) {
	declared := []string{`C:\Sources\acme\coher`, `C:\Sources\acme\knowledge base`}
	approvedList := map[string]bool{RepositoryKey(`C:\Sources\acme\coher`): true}
	base := func(p string) bool { return approvedList[RepositoryKey(p)] }
	judge := func(p string) bool { return BrowserApproved(p, declared, base) }

	a := listUnder(t, `C:\Sources\acme`, judge)
	if !a.WithToApprove || !a.ToApprove {
		t.Errorf("acme (hors dépôt, non approuvé) : %+v", a)
	}
	expected := map[string]bool{"coher": false, "knowledge base": true, "source_matrix": true, "source_matrix_main": true}
	for _, e := range a.Entries {
		if !e.WithToApprove || e.ToApprove != expected[e.Name] {
			t.Errorf("%s : à approuver %v (%v)", e.Name, e.ToApprove, e.WithToApprove)
		}
	}
	// A subfolder of an approved repository takes its value.
	a = listUnder(t, `c:/sources/acme/COHER`, judge)
	if a.ToApprove || a.Entries[0].ToApprove {
		t.Errorf("sous-dossier d'un dépôt approuvé dit à approuver : %+v", a)
	}
}

func TestBrowseWindowsTruncated(t *testing.T) {
	d := alien()
	var many []WindowsEntry
	for i := 0; i <= MaxEntries; i++ {
		many = append(many, WindowsEntry{Name: fmt.Sprintf("d%04d", i), Folder: true})
	}
	many = append(many, WindowsEntry{Name: "fichier.txt"})
	d.entries[WindowsKey(`C:\Sources\perso`)] = many
	a, err := ListWindowsDir(`C:\Sources\perso`, testRules(), testProfile, browseDisk(d), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Truncate || len(a.Entries) != MaxEntries || a.Entries[0].Name != "d0000" {
		t.Errorf("tronqué %v, %d entrées", a.Truncate, len(a.Entries))
	}
}

func TestBrowseWindowsUnreadableDisk(t *testing.T) {
	d := browseDisk(alien())
	read := d.Read
	d.Read = func(p string) ([]WindowsEntry, error) {
		if WindowsKey(p) == WindowsKey(`C:\Sources\acme`) {
			return nil, errors.New("accès refusé")
		}
		return read(p)
	}
	_, err := ListWindowsDir(`C:\Sources\acme`, testRules(), testProfile, d, nil)
	var refusal *contract.Refusal
	if !errors.As(err, &refusal) {
		t.Errorf("dossier illisible : %v", err)
	}
}

// AllowedPath on Windows follows the browser's rule — a junction under a
// root (which filepath.EvalSymlinks no longer resolves since Go 1.23) is
// never the folder of a session, nor what it contains.
func TestWindowsAllowedPathBrowserRule(t *testing.T) {
	f := alien()
	// A junction under C:\Sources whose target (outside the roots) can be
	// read through it, as on the real disk.
	f.entries[WindowsKey(`C:\Sources\acme`)] = append(f.entries[WindowsKey(`C:\Sources\acme`)],
		WindowsEntry{Name: "j", Folder: true, Reparse: true})
	f.entries[WindowsKey(`C:\Sources\acme\j`)] = []WindowsEntry{{Name: "secret", Folder: true}}
	f.entries[WindowsKey(`C:\Sources\acme\j\secret`)] = []WindowsEntry{}
	d := browseDisk(f)
	always := func(string) bool { return true }
	for path, expected := range map[string]string{
		`C:\Sources\acme\coher`:          `C:\Sources\acme\coher`,
		`c:/sources/ACME/knowledge base`: `C:\Sources\acme\knowledge base`,
		`C:\Sources\acme\coher\.`:        `C:\Sources\acme\coher`,
		`c:\SOURCES`:                     `C:\Sources`,
		testProfile + `\Desktop`:         testProfile + `\Desktop`,
	} {
		if c, ok := WindowsAllowedPath(path, testRules(), testProfile, d, always); !ok || c != expected {
			t.Errorf("%q : %q %v, attendu %q", path, c, ok, expected)
		}
	}
	for _, path := range []string{
		`C:\Sources\acme\j`, `C:\Sources\acme\j\secret`, `c:\sources\acme\J\secret`,
		testProfile + `\Lien`, testProfile + `\lien\proj`,
		testProfile + `\APPDAT~1`, testProfile + `\AppData.`, testProfile + `\AppData `, testProfile + `\Desktop:flux`,
		testProfile + `\AppData\Local\x`, testProfile + `\OneDrive\proj`,
		`\\serveur\partage`, `\\?\C:\Sources`, `C:\Sources\..\Windows`, "relatif", `C:\Windows`, `C:\Users`,
		testProfile + `\Absent`, `C:\Sources\acme\source_matrix_main\.git`,
	} {
		if c, ok := WindowsAllowedPath(path, testRules(), testProfile, d, always); ok {
			t.Errorf("%q permis (%q)", path, c)
		}
	}
	// The root itself must exist; without rules, nothing is allowed.
	if _, ok := WindowsAllowedPath(`C:\Sources`, testRules(), testProfile, d, func(string) bool { return false }); ok {
		t.Error("racine absente permise")
	}
	if _, ok := WindowsAllowedPath(`C:\Sources\acme\coher`, nil, testProfile, d, always); ok {
		t.Error("sans règles : permis")
	}
}
