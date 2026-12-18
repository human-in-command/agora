package connector

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

// StarterMode is the sub-capability of the launch the connector declares when it can prepare
// the starter folder: the folder a newcomer's first thread works in, when they have no
// project yet. The server only asks for it from a connector that declares it.
const StarterMode = "starter"

// starterStore owns the starter folder: `<home>/Odea/first-thread`, a git repository
// created by the connector on request, and the record of the real path it created. Nothing
// else is ever taken for the starter folder: not a folder that already exists, not a link,
// not a neighbour, a child or a parent of it.
type starterStore struct {
	mu        sync.Mutex
	home      string
	goos      string
	statePath string                 // the record: {"path": "<real path>"}
	gitInit   func(dir string) error // creates the repository
	hasGit    func() bool            // git is installed
}

func newStarterStore(home, statePath string) *starterStore {
	return &starterStore{home: home, goos: runtime.GOOS, statePath: statePath, gitInit: gitInit,
		hasGit: func() bool { _, err := exec.LookPath("git"); return err == nil }}
}

func gitInit(dir string) error {
	cmd := exec.Command("git", "-C", dir, "init", "--quiet")
	cmd.Stdin = nil
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %w: %s", err, out)
	}
	return nil
}

// target is where the starter folder lives, from the home folder.
func (s *starterStore) target() string { return filepath.Join(s.home, "Odea", "first-thread") }

// supported: the connector can prepare the folder here (git is there, the home folder and
// the record file are known).
func (s *starterStore) supported() bool {
	return s != nil && filepath.IsAbs(s.home) && s.statePath != "" && s.hasGit()
}

type starterRecord struct {
	Path string `json:"path"`
}

func (s *starterStore) record() string {
	raw, err := os.ReadFile(s.statePath)
	if err != nil {
		return ""
	}
	var r starterRecord
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	return r.Path
}

func isRealDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0
}

// is: `folder` is the starter folder this connector created, exactly: its real path equals
// the recorded one, which equals the real path of the target, and it is a plain folder.
func (s *starterStore) is(folder string) bool {
	if s == nil || folder == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.record()
	if rec == "" {
		return false
	}
	real := machine.RealPath(folder)
	return turnspine.SamePath(s.goos, real, rec) &&
		turnspine.SamePath(s.goos, rec, machine.RealPath(s.target())) && isRealDir(rec)
}

// ensure returns the real path of the starter folder, creating it the first time. It never
// adopts a folder it did not create: if the target exists without being recorded (a folder,
// a file or a link), it refuses.
func (s *starterStore) ensure() (string, error) {
	if !s.supported() {
		return "", contract.NewRefusal("the starter folder cannot be prepared on this machine (git or the home folder is missing)")
	}
	target := s.target()
	if s.is(target) {
		return s.record(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec := s.record(); rec != "" {
		// Recorded, but no longer a plain folder at that place: someone replaced it.
		if _, err := os.Lstat(target); err == nil {
			return "", contract.NewRefusal("%s exists but is not the starter folder Odea created; it is left untouched", target)
		}
	}
	if _, err := os.Lstat(target); err == nil {
		return "", contract.NewRefusal("%s already exists and was not created by Odea; it is left untouched", target)
	}
	parent := filepath.Dir(target)
	if st, err := os.Lstat(parent); err == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", contract.NewRefusal("%s is not a plain folder; the starter folder is not created in it", parent)
		}
	} else if err := os.Mkdir(parent, 0o755); err != nil {
		return "", contract.NewFailure("cannot create %s: %v", parent, err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		return "", contract.NewFailure("cannot create %s: %v", target, err)
	}
	if err := s.gitInit(target); err != nil {
		_ = os.Remove(target)
		return "", contract.NewFailure("cannot prepare the starter folder: %v", err)
	}
	real := machine.RealPath(target)
	if err := s.write(real); err != nil {
		return "", contract.NewFailure("cannot record the starter folder: %v", err)
	}
	return real, nil
}

func (s *starterStore) write(real string) error {
	raw, err := json.Marshal(starterRecord{Path: real})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0o700); err != nil {
		return err
	}
	tmp := s.statePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath)
}

func (c *Connector) starterStore() *starterStore {
	c.starterOnce.Do(func() {
		if c.StarterState != "" {
			c.starter = newStarterStore(machine.PersonalFolder(), c.StarterState)
		}
	})
	return c.starter
}

// EnsureStarter returns the real path of the starter folder, preparing it if needed.
func (c *Connector) EnsureStarter() (string, error) {
	s := c.starterStore()
	if s == nil {
		return "", contract.NewRefusal("the starter folder is not available on this machine")
	}
	return s.ensure()
}

// StarterSupported: this connector can prepare the starter folder (what it declares).
func (c *Connector) StarterSupported() bool { return c.starterStore().supported() }

// TrustForLaunch is the trust judge wired to the tools: a folder under a confirmed root,
// or exactly the starter folder.
func (c *Connector) TrustForLaunch(folder string) bool {
	return c.UnderConfirmedRoot(folder) || c.starterStore().is(folder)
}

// ApprovedForLaunch is the approval judge wired to the tools: an approved repository, or
// exactly the starter folder.
func (c *Connector) ApprovedForLaunch(repo string) bool {
	return c.RepositoryApproved(repo) || c.starterStore().is(repo)
}

// withoutStarter drops the starter folder from discovered repositories: the tools' history
// now holds it, but it is not a project of the machine and must never be offered for approval.
func (c *Connector) withoutStarter(lines []machine.Row) []machine.Row {
	s := c.starterStore()
	var out []machine.Row
	for _, l := range lines {
		if !s.is(l.Path) {
			out = append(out, l)
		}
	}
	if out == nil {
		return lines[:0:0]
	}
	return out
}

// launchFolder resolves where a launch works: the starter folder (on its own, and only if
// this connector declared it can prepare it), an allowed folder, or a declared repository.
// A non-nil result is the answer to give instead of launching; path is empty when nothing
// was found.
func (c *Connector) launchFolder(name string, e contract.State, p *pyjson.Object) (string, *pyjson.Object, error) {
	if pyjson.Truthy(p.Get("starter")) {
		return c.starterLaunch(name, e, p)
	}
	if pyjson.Truthy(p.Get("folder")) {
		return c.allowedLaunchFolder(p)
	}
	return c.declaredRepoPath(name, p)
}

func (c *Connector) starterLaunch(name string, e contract.State, p *pyjson.Object) (string, *pyjson.Object, error) {
	if pyjson.Truthy(p.Get("folder")) || pyjson.Truthy(p.Get("repository")) {
		return "", result("rejected", "starter folder: a launch names either the starter folder or a project, not both"), nil
	}
	if y, ok := e.(contract.Yes); !ok || !y.HasMode(StarterMode) {
		return "", result("rejected", "starter folder not available for "+name+" on this machine"), nil
	}
	real, err := c.EnsureStarter()
	if err == nil {
		return real, nil, nil
	}
	if res, ok := errorStatus(err); ok {
		return "", res, nil
	}
	return "", nil, err
}

func (c *Connector) allowedLaunchFolder(p *pyjson.Object) (string, *pyjson.Object, error) {
	if ch, ok := c.AllowedFolder(p.Get("folder")); ok {
		return ch, nil, nil
	}
	// a vanished folder (worktree deleted before the successor)
	// is not "outside the roots": say it as it is.
	if d, _ := p.Get("folder").(string); filepath.IsAbs(d) && !machine.IsDir(d) {
		return "", result("rejected", "folder "+d+" missing on this machine (deleted?)"), nil
	}
	return "", result("rejected", "folder "+pyjson.Str(p.Get("folder"))+" outside allowed roots on this machine"), nil
}

func (c *Connector) declaredRepoPath(name string, p *pyjson.Object) (string, *pyjson.Object, error) {
	path := c.repoPath(name, p.Get("repository"))
	if path != "" || !pyjson.Truthy(p.Get("repository")) || c.Rules() == nil {
		return path, nil, nil
	}
	if c.Reread(true) {
		if err := c.Declare(); err != nil {
			return "", nil, err
		}
	}
	return c.repoPath(name, p.Get("repository")), nil, nil
}
