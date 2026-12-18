package connector

// The project judge wired to every tool: the same approval rule whatever the
// tool, for a git repository and for a plain folder (machine.ResolveProject).

import (
	"os"
	"path/filepath"
	"runtime"

	"agora/connector/internal/machine"
)

// FolderApproved: a plain folder (outside git) is a project only by its own
// explicit tick in the Machines view — never by a trusted root, which grants
// new git repositories only — and never when it is a confirmed root or holds
// one. The starter folder counts as ticked.
func (c *Connector) FolderApproved(folder string) bool {
	if c.starterStore().is(folder) {
		return true
	}
	k := machine.RepositoryKey(folder)
	if k == "" {
		return false
	}
	c.mu.Lock()
	ticked := c.choices["depots"][k] == "confirme"
	c.mu.Unlock()
	return ticked && !machine.RootConflict(runtime.GOOS, folder, c.confirmedRoots())
}

// ProjectApproved: the judge of contract.ApprovalJudge — the repository's
// tick for a git project, the folder's own tick for a plain folder.
func (c *Connector) ProjectApproved(root string) bool {
	if hasGitMarker(root) {
		return c.RepositoryApproved(root) || c.starterStore().is(root)
	}
	return c.FolderApproved(root)
}

// ProjectRules: what machine.ResolveProject reads here.
func (c *Connector) ProjectRules() machine.ProjectRules {
	return machine.ProjectRules{
		Home: machine.PersonalFolder(), Goos: runtime.GOOS,
		GitRoot: machine.GitRoot, WorkRoot: machine.WorkRoot, Real: machine.RealPath,
		Approved: c.FolderApproved, Roots: c.confirmedRoots,
	}
}

func (c *Connector) confirmedRoots() []string {
	r := c.Rules()
	if r == nil {
		return nil
	}
	return r.Roots
}

// hasGitMarker: the folder carries its own `.git` (folder or file).
func hasGitMarker(folder string) bool {
	_, err := os.Lstat(filepath.Join(folder, ".git"))
	return err == nil
}

// DeclaredProjectRoot: the root of the project a session started in `cwd`
// declares itself in. A plain folder counts only when the owner approved it:
// without the tick the session is not declared (so it never wakes up). ""
// when no project can exist there (home directory, disk root, a root).
func (c *Connector) DeclaredProjectRoot(cwd string) string {
	p, err := machine.ResolveProject(cwd, c.ProjectRules())
	if err != nil || (p.Kind == machine.ProjectFolder && !c.FolderApproved(p.Root)) {
		return ""
	}
	return p.Root
}
