package machine

// The repository of a working folder: the git root (through `git`, on the
// three systems), and the effective repository of a hook shim signal (the
// declared repository, otherwise this root). Moved from
// `internal/delivery`: pure functions, without a dependency on the core,
// which the ZCode adapter needs just like `delivery` — a leaf package both
// can import without a cycle. Named differently from `RepositoryOf`
// (discovery.go, POSIX only, past sessions): same root word ("repository"),
// different objects.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// GitRoot follows `racine_git`: the root of the MAIN repository of the
// folder, or "".
func GitRoot(cwd string) string {
	return gitRoot(cwd, 5*time.Second)
}

// gitRoot: GitRoot, with an explicit timeout — short for whoever answers
// the ZCode hook shim (RepositoryAllowed: it waits for its answer before
// declaring).
func gitRoot(cwd string, timeout time.Duration) string {
	cmd, end := CommandWithTimeout(timeout, "git", "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	defer end()
	cmd.Stdin = nil
	output, err := cmd.Output()
	s := strings.TrimSpace(string(output))
	if err != nil || s == "" {
		return ""
	}
	if filepath.Base(s) == ".git" {
		return filepath.Dir(s)
	}
	return s
}

// WorkRoot: the root of the working tree of the folder
// (`--show-toplevel`) — a worktree for a worktree folder, never walked back
// up to the main repository (GitRoot); "" outside a repository.
func WorkRoot(cwd string) string {
	return workRoot(cwd, 5*time.Second)
}

// workRoot: WorkRoot, with an explicit timeout (gitRoot).
func workRoot(cwd string, timeout time.Duration) string {
	cmd, end := CommandWithTimeout(timeout, "git", "-C", cwd, "rev-parse", "--show-toplevel")
	defer end()
	cmd.Stdin = nil
	output, err := cmd.Output()
	s := strings.TrimSpace(string(output))
	if err != nil || s == "" {
		return ""
	}
	return filepath.Clean(s)
}

// WorktreeOf: the MAIN repository of which `dossier` is a linked worktree —
// `.git` is a file there, and the main repository registered it (`git
// worktree list`): a fabricated `.git` pointing to a repository is not
// enough. "" otherwise (not a worktree, subfolder of a worktree, the main
// repository itself).
func WorktreeOf(folder string) string {
	return worktreeOf(folder, 5*time.Second)
}

// worktreeOf: WorktreeOf, with an explicit timeout (gitRoot).
func worktreeOf(folder string, timeout time.Duration) string {
	if info, err := os.Lstat(filepath.Join(folder, ".git")); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	mainTree := gitRoot(folder, timeout)
	if mainTree == "" {
		return ""
	}
	cmd, end := CommandWithTimeout(timeout, "git", "-C", mainTree, "worktree", "list", "--porcelain")
	defer end()
	cmd.Stdin = nil
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	real := RealPath(folder)
	for i, w := range listedWorktrees(string(output)) {
		if i == 0 { // the first one: the main repository itself
			continue
		}
		if sameDir(RealPath(w), real) {
			return mainTree
		}
	}
	return ""
}

// IsWorktreeOf: is `dossier` a linked worktree of the MAIN repository
// `principal` — its root, or a subfolder of its working tree (a session
// works there too)? The question is asked about the DECLARED repository of a
// session (this is how RepositoryAllowed recognizes a worktree kept outside its
// repository, `../link-wt/<lot>`), not about the folder alone like
// WorktreeOf; a repository nested in the worktree has its own root and is
// nobody's worktree. The timeout bounds each git call (three at worst): the
// caller is answering the hook shim, which waits.
func IsWorktreeOf(folder, mainTree string, timeout time.Duration) bool {
	if w := worktreeOf(folder, timeout); w != "" {
		return sameDir(w, mainTree)
	}
	tr := workRoot(folder, timeout)
	if tr == "" || tr == folder {
		return false
	}
	w := worktreeOf(tr, timeout)
	return w != "" && sameDir(w, mainTree)
}

// listedWorktrees: the paths of the `worktree <path>` blocks of `git
// worktree list --porcelain`, in order (the main repository first).
func listedWorktrees(output string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if c, ok := strings.CutPrefix(l, "worktree "); ok && strings.TrimSpace(c) != "" {
			out = append(out, strings.TrimSpace(c))
		}
	}
	return out
}

// sameDir: two equal paths, without case on Windows (where git writes
// `C:/…`).
func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// NoRepository: the repository of a session without a repository
// (AGORA_REPO=aucun).
const NoRepository = "aucun"

// EffectiveRepository follows `depot_de` (formerly `livraison.DepotDe`): the
// repository declared by the signal if set, otherwise the name of the git
// root; outside a repository, NoRepository (the session is declared as with
// AGORA_REPO=aucun, instead of not being declared — an agent has no way to
// set the variable afterwards).
func EffectiveRepository(cwd, repo string, root func(string) string) string {
	if d := strings.TrimSpace(repo); d != "" {
		return d
	}
	if r := root(cwd); r != "" {
		return filepath.Base(r)
	}
	return NoRepository
}
