package machine

import (
	"strings"
	"testing"
)

// rulesFor: a machine with the given git roots (folder prefix → root) and the
// explicit ticks of plain folders.
func rulesFor(git map[string]string, ticked ...string) ProjectRules {
	return ProjectRules{
		Home: "/home/u",
		Goos: "linux",
		GitRoot: func(f string) string {
			for prefix, root := range git {
				if f == prefix || strings.HasPrefix(f, prefix+"/") {
					return root
				}
			}
			return ""
		},
		WorkRoot: func(f string) string {
			for prefix, root := range git {
				if f == prefix || strings.HasPrefix(f, prefix+"/") {
					return prefix
				}
				_ = root
			}
			return ""
		},
		Approved: func(p string) bool {
			for _, t := range ticked {
				if t == p {
					return true
				}
			}
			return false
		},
		Roots: func() []string { return []string{"/work"} },
	}
}

func TestResolveProjectGitKeepsItsRoot(t *testing.T) {
	r := rulesFor(map[string]string{"/work/app": "/work/app"})
	p, err := ResolveProject("/work/app/sub/dir", r)
	if err != nil || p.Kind != ProjectGit || p.Root != "/work/app" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

func TestResolveProjectSubmoduleBelongsToEnclosingProject(t *testing.T) {
	r := rulesFor(map[string]string{"/work/app/mod": "/work/app/.git/modules/mod"})
	p, err := ResolveProject("/work/app/mod", r)
	if err != nil || p.Root != "/work/app" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

func TestResolveProjectFolderIsItselfWhenNothingApprovedAbove(t *testing.T) {
	p, err := ResolveProject("/work/notes", rulesFor(nil))
	if err != nil || p.Kind != ProjectFolder || p.Root != "/work/notes" || p.Work != "/work/notes" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

// Rule 1: a subfolder of an approved folder is that folder's project.
func TestResolveProjectSubfolderGoesUpToClosestApprovedFolder(t *testing.T) {
	r := rulesFor(nil, "/work/notes", "/work/notes/deep")
	p, err := ResolveProject("/work/notes/deep/x/y", r)
	if err != nil || p.Root != "/work/notes/deep" {
		t.Fatalf("closest approved: got %+v, %v", p, err)
	}
	p, _ = ResolveProject("/work/notes/other", r)
	if p.Root != "/work/notes" {
		t.Fatalf("got %+v", p)
	}
}

// Rule 2: a git repository inside an approved folder is its own project.
func TestResolveProjectGitInsideApprovedFolderStaysApart(t *testing.T) {
	r := rulesFor(map[string]string{"/work/notes/repo": "/work/notes/repo"}, "/work/notes")
	p, err := ResolveProject("/work/notes/repo/src", r)
	if err != nil || p.Kind != ProjectGit || p.Root != "/work/notes/repo" {
		t.Fatalf("got %+v, %v", p, err)
	}
	if CheckProject(p, func(string) bool { return false }) == nil {
		t.Fatal("approving the folder must not approve the repository it holds")
	}
}

// Rule 3: a confirmed root, or a folder holding one, is never a project.
func TestResolveProjectRefusesConfirmedRootAndItsParents(t *testing.T) {
	r := rulesFor(nil)
	r.Roots = func() []string { return []string{"/work/sub"} }
	for _, f := range []string{"/work/sub", "/work"} {
		if _, err := ResolveProject(f, r); err == nil || !strings.Contains(err.Error(), "scans for projects") {
			t.Errorf("%s: want root refusal, got %v", f, err)
		}
	}
	if _, err := ResolveProject("/work/sub/inside", rulesFor(nil)); err != nil {
		t.Errorf("a folder below the root is fine: %v", err)
	}
}

func TestResolveProjectRootSymlinksAreResolvedBeforeComparing(t *testing.T) {
	r := rulesFor(nil)
	r.Roots = func() []string { return []string{"/link"} }
	r.Real = func(p string) string {
		if p == "/link" {
			return "/work/real"
		}
		return p
	}
	if _, err := ResolveProject("/work/real", r); err == nil {
		t.Fatal("a folder equal to a root through a link must be refused")
	}
}

func TestResolveProjectRefusesHomeAndDiskRoot(t *testing.T) {
	for _, f := range []string{"/home/u", "/"} {
		if _, err := ResolveProject(f, rulesFor(nil)); err == nil || !strings.Contains(err.Error(), "home directory or a disk root") {
			t.Errorf("%s: got %v", f, err)
		}
	}
	// a versioned home is still the home
	r := rulesFor(map[string]string{"/home/u": "/home/u"})
	if _, err := ResolveProject("/home/u/dotfiles", r); err == nil {
		t.Error("home under git must stay refused")
	}
	// an approved home never opens anything
	if _, err := ResolveProject("/home/u/x", rulesFor(nil, "/home/u")); err == nil {
		t.Error("an approved home must stay refused")
	}
}

func TestResolveProjectRefusesRelativeOrEmptyFolder(t *testing.T) {
	for _, f := range []string{"", "rel/dir"} {
		if _, err := ResolveProject(f, rulesFor(nil)); err == nil {
			t.Errorf("%q must be refused", f)
		}
	}
}

// Rule 4: git init later in an approved folder keeps the same project root,
// so the same approval and history.
func TestResolveProjectGitInitKeepsTheProjectRoot(t *testing.T) {
	before, _ := ResolveProject("/work/notes/a", rulesFor(nil, "/work/notes"))
	after, _ := ResolveProject("/work/notes/a", rulesFor(map[string]string{"/work/notes": "/work/notes"}, "/work/notes"))
	if before.Root != "/work/notes" || after.Root != before.Root {
		t.Fatalf("before %+v after %+v", before, after)
	}
	if before.Kind != ProjectFolder || after.Kind != ProjectGit {
		t.Fatalf("kinds: %v %v", before.Kind, after.Kind)
	}
}

func TestCheckProjectUsesTheJudgeAndRefusesWithTheSharedMessage(t *testing.T) {
	p := Project{Root: "/work/notes", Work: "/work/notes", Kind: ProjectFolder}
	if err := CheckProject(p, func(string) bool { return true }); err != nil {
		t.Fatalf("approved: %v", err)
	}
	for _, judge := range []func(string) bool{nil, func(string) bool { return false }} {
		err := CheckProject(p, judge)
		if err == nil || !strings.Contains(err.Error(), "project not approved") || !strings.Contains(err.Error(), "Machines view") {
			t.Fatalf("got %v", err)
		}
	}
}

func TestRootConflict(t *testing.T) {
	roots := []string{"/work/sub"}
	for f, want := range map[string]bool{"/work/sub": true, "/work": true, "/": true, "/work/sub/in": false, "/work/other": false, "/worker": false} {
		if got := RootConflict("linux", f, roots); got != want {
			t.Errorf("%s: got %v", f, got)
		}
	}
	if !RootConflict("windows", `C:\Work`, []string{`c:\work\sub`}) {
		t.Error("windows compares without case")
	}
}
