package machine

// The project of a working folder: the one rule every tool applies before it
// launches, resumes or declares a session. A project is a folder the owner
// approved on this machine. Inside a git repository, the project is the root
// of that repository (a submodule belongs to its enclosing project); anywhere
// else it is the closest approved folder above the working folder, or the
// folder itself when none is approved yet (the approval check then refuses
// it). Pure: git, symlink resolution and the approval judge are injected.

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"odea/connector/internal/contract"
)

// ProjectKind: what a project root is. Closed list.
type ProjectKind string

const (
	// ProjectGit: the root of a git repository.
	ProjectGit ProjectKind = "git"
	// ProjectFolder: an approved folder outside any git repository.
	ProjectFolder ProjectKind = "folder"
)

// Project: where a session is anchored. Root names and approves it (the key
// the owner ticks); Work is where the agent runs (a worktree of a git project,
// otherwise the root itself).
type Project struct {
	Root string
	Work string
	Kind ProjectKind
}

// ProjectRules: what ResolveProject reads from the machine.
type ProjectRules struct {
	Home     string
	Goos     string
	GitRoot  func(folder string) string // main repository root, "" outside git
	WorkRoot func(folder string) string // working tree root, "" outside git
	Real     func(path string) string   // symlinks resolved; nil: as is
	Approved func(path string) bool     // the explicit tick of a plain folder; nil: none
	Roots    func() []string            // confirmed roots (scanned by Odea); nil: none
}

// ResolveProject: the project of `folder`, or the refusal. It does not check
// the approval of the project (CheckProject does), only that a project can
// exist there: never the home directory, a disk root, nor a confirmed root or a
// folder holding one.
func ResolveProject(folder string, r ProjectRules) (Project, error) {
	if folder == "" || !filepath.IsAbs(folder) {
		return Project{}, contract.NewRefusal("folder not found on this machine: %q", folder)
	}
	real := r.real(folder)
	p := Project{Kind: ProjectGit}
	if p.Root = enclosingProject(r.callGit(r.GitRoot, real)); p.Root != "" {
		if p.Work = r.callGit(r.WorkRoot, real); p.Work == "" {
			p.Work = p.Root
		}
	} else {
		p.Kind, p.Root = ProjectFolder, r.approvedAbove(real)
		p.Work = p.Root
	}
	for _, x := range []string{p.Root, p.Work} {
		if r.samePath(x, r.Home) || filepath.Dir(filepath.Clean(x)) == filepath.Clean(x) {
			return Project{}, contract.NewRefusal("never launch an agent on %s: the home directory or a disk root "+
				"would include the entire profile", x)
		}
	}
	if p.Kind == ProjectFolder {
		if RootConflict(r.Goos, p.Root, r.confirmedRoots()) {
			return Project{}, contract.NewRefusal("%s is a folder Odea scans for projects (or holds one): "+
				"approve a project folder inside it, not the root", p.Root)
		}
	}
	return p, nil
}

// CheckProject: the project is approved by the owner, otherwise the refusal
// (the same one for every tool). `approved` is the connector's judge: the tick
// of a git repository (a trusted root may grant it to new repositories) or the
// explicit tick of a plain folder (never granted by a trusted root).
func CheckProject(p Project, approved func(string) bool) error {
	if approved == nil || !approved(p.Root) {
		return contract.NewProjectNotApprovedRefusal(contract.RefusalRepositoryNotApproved + " — " + p.Root)
	}
	return nil
}

func (r ProjectRules) real(p string) string {
	if r.Real == nil {
		return filepath.Clean(p)
	}
	return r.Real(p)
}

func (r ProjectRules) callGit(f func(string) string, folder string) string {
	if f == nil {
		return ""
	}
	return f(folder)
}

func (r ProjectRules) confirmedRoots() []string {
	if r.Roots == nil {
		return nil
	}
	out := make([]string, 0, 4)
	for _, x := range r.Roots() {
		out = append(out, r.real(x))
	}
	return out
}

func (r ProjectRules) samePath(x, y string) bool { return samePathOn(r.Goos, x, y) }

func samePathOn(goos, x, y string) bool {
	x, y = filepath.Clean(x), filepath.Clean(y)
	if goos == "windows" {
		return strings.EqualFold(x, y)
	}
	return x == y
}

// RootConflict: `folder` is a confirmed root or holds one — a root is where
// Odea looks for projects, never a project itself. Roots are compared as given:
// the caller resolves symlinks first.
func RootConflict(goos, folder string, roots []string) bool {
	folder = foldPath(goos, folder)
	for _, root := range roots {
		root = foldPath(goos, root)
		if folder == root || strings.HasPrefix(root, strings.TrimSuffix(folder, "/")+"/") {
			return true
		}
	}
	return false
}

// foldPath: a path as comparable text — forward slashes, no case on Windows.
func foldPath(goos, p string) string {
	if goos == "windows" {
		return path.Clean(strings.ToLower(strings.ReplaceAll(p, `\`, "/")))
	}
	return path.Clean(filepath.ToSlash(p))
}

// approvedAbove: the closest approved folder at or above `folder`; the folder
// itself when none is approved.
func (r ProjectRules) approvedAbove(folder string) string {
	if r.Approved == nil {
		return folder
	}
	for d := filepath.Clean(folder); ; {
		if r.Approved(d) {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return folder
		}
		d = parent
	}
}

// enclosingProject: a submodule's git directory (`…/.git/modules/x`) belongs
// to its enclosing project.
func enclosingProject(root string) string {
	if i := strings.Index(filepath.ToSlash(root), "/.git/modules/"); i > 0 {
		return root[:i]
	}
	return root
}

// HostProjectRules: the rules of this host for an adapter that has no home or
// work-root primitive of its own; `gitRoot` nil: GitRoot.
func HostProjectRules(gitRoot func(string) string, approved func(string) bool) ProjectRules {
	if gitRoot == nil {
		gitRoot = GitRoot
	}
	return ProjectRules{Home: PersonalFolder(), Goos: runtime.GOOS, GitRoot: gitRoot, WorkRoot: WorkRoot,
		Real: RealPath, Approved: approved}
}

// CheckedProject: ResolveProject, then the approval check — the whole
// pre-flight of a spawn or a resumption.
func CheckedProject(folder string, r ProjectRules, judge func(string) bool) (Project, error) {
	p, err := ResolveProject(folder, r)
	if err != nil {
		return Project{}, err
	}
	return p, CheckProject(p, judge)
}
