package connector

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// projectBench: a confirmed, trusted root holding a plain folder and a git
// repository; the owner ticked the plain folder only when `ticked`.
func projectBench(t *testing.T, ticked bool) (c *Connector, root, notes, repo string) {
	t.Helper()
	root = machine.RealPath(t.TempDir())
	notes, repo = filepath.Join(root, "notes"), filepath.Join(root, "repo")
	for _, d := range []string{filepath.Join(notes, "sub"), filepath.Join(repo, ".git")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c = &Connector{states: map[string]string{}, repos: map[string]repos{},
		choices: Choices{"racines": {root: "confirme"}, "racines_confiance": {root: "confirme"}, "depots": {}},
		rules:   &contract.Rules{Roots: []string{root}}}
	if ticked {
		c.choices["depots"][notes] = "confirme"
	}
	return c, root, notes, repo
}

// A trusted root approves its new git repositories, never the plain folders below it.
func TestFolderApprovalIsExplicitEvenUnderATrustedRoot(t *testing.T) {
	c, _, notes, repo := projectBench(t, false)
	if !c.ProjectApproved(repo) {
		t.Fatal("a git repository under a trusted root stays approved")
	}
	if c.ProjectApproved(notes) || c.FolderApproved(notes) {
		t.Fatal("a trusted root must not approve a plain folder")
	}
	c.choices["depots"][notes] = "confirme"
	if !c.ProjectApproved(notes) {
		t.Fatal("a ticked plain folder is approved")
	}
	c.choices["depots"][notes] = "exclu"
	if c.ProjectApproved(notes) {
		t.Fatal("an excluded folder is not approved")
	}
}

// A confirmed root is never a project, ticked or not; neither is a folder holding one.
func TestConfirmedRootCannotBeApprovedAsProject(t *testing.T) {
	c, root, _, _ := projectBench(t, false)
	c.choices["depots"][root] = "confirme"
	c.choices["depots"][filepath.Dir(root)] = "confirme"
	if c.FolderApproved(root) || c.FolderApproved(filepath.Dir(root)) {
		t.Fatal("a root, or a folder that holds it, was approved as a project")
	}
}

// A subfolder of an approved plain folder declares the approved folder; an
// unapproved folder, or the home directory, declares nothing.
func TestDeclaredProjectRoot(t *testing.T) {
	c, root, notes, _ := projectBench(t, true)
	if got := c.DeclaredProjectRoot(filepath.Join(notes, "sub")); got != notes {
		t.Errorf("subfolder: %q", got)
	}
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := c.DeclaredProjectRoot(other); got != "" {
		t.Errorf("unapproved folder declared as %q", got)
	}
	if got := c.DeclaredProjectRoot(machine.PersonalFolder()); got != "" {
		t.Errorf("home directory declared as %q", got)
	}
}

// A hook shim outside git has no project name: the folder's own approval decides.
func TestRepositoryAllowedOutsideGitFollowsFolderApproval(t *testing.T) {
	c, _, notes, _ := projectBench(t, true)
	if ok, known := c.RepositoryAllowed("zcode", "", filepath.Join(notes, "sub")); !ok || !known {
		t.Error("approved folder refused")
	}
	c.choices["depots"][notes] = ""
	if ok, _ := c.RepositoryAllowed("zcode", "", filepath.Join(notes, "sub")); ok {
		t.Error("unapproved folder allowed")
	}
	c.choices["depots"][notes] = "confirme"
	c.states["zcode"] = "exclu"
	if ok, _ := c.RepositoryAllowed("zcode", "", notes); ok {
		t.Error("excluded tool allowed")
	}
}
