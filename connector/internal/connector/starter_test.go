package connector

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"agora/connector/internal/machine"
)

// fakeStore: a starter store under a temporary home, whose "git init" only makes the
// folder look like a repository.
func fakeStore(t *testing.T) (*starterStore, string) {
	t.Helper()
	home := t.TempDir()
	s := newStarterStore(home, filepath.Join(home, ".odea", "state", "starter.json"))
	s.hasGit = func() bool { return true }
	s.gitInit = func(dir string) error { return os.Mkdir(filepath.Join(dir, ".git"), 0o755) }
	return s, home
}

func TestStarterCreatedOnceAndRecognisedExactly(t *testing.T) {
	s, home := fakeStore(t)
	path, err := s.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if !isRealDir(filepath.Join(path, ".git")) || filepath.Base(path) != "first-thread" || filepath.Base(filepath.Dir(path)) != "Odea" {
		t.Fatalf("starter folder = %s", path)
	}
	again, err := s.ensure()
	if err != nil || again != path {
		t.Fatalf("second ensure = %q, %v; want the same folder", again, err)
	}
	if !s.is(path) {
		t.Fatal("the starter folder is not recognised")
	}
	for name, other := range map[string]string{
		"home":    home,
		"parent":  filepath.Dir(path),
		"child":   filepath.Join(path, "src"),
		"sibling": path + "-2",
		"empty":   "",
	} {
		if s.is(other) {
			t.Errorf("%s %q is taken for the starter folder", name, other)
		}
	}
}

func TestStarterNeverAdoptsAnExistingFolder(t *testing.T) {
	s, home := fakeStore(t)
	existing := filepath.Join(home, "Odea", "first-thread")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ensure(); err == nil {
		t.Fatal("an existing, unrecorded folder was adopted")
	}
	if s.is(existing) {
		t.Fatal("an existing, unrecorded folder is taken for the starter folder")
	}
	if _, err := os.Stat(filepath.Join(existing, ".git")); err == nil {
		t.Fatal("git init ran in a folder Odea did not create")
	}
	if _, err := os.Stat(s.statePath); err == nil {
		t.Fatal("an existing folder was recorded")
	}
}

func TestStarterRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	s, home := fakeStore(t)
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "Odea"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, "Odea", "first-thread")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ensure(); err == nil {
		t.Fatal("a link was taken for the starter folder")
	}
	if s.is(elsewhere) || s.is(filepath.Join(home, "Odea", "first-thread")) {
		t.Fatal("a link target is taken for the starter folder")
	}
	// The parent as a link: nothing is created inside it.
	s2, home2 := fakeStore(t)
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(home2, "Odea")); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.ensure(); err == nil {
		t.Fatal("the starter folder was created through a linked parent")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("something was created in the link target: %v", entries)
	}
}

func TestStarterReplacedByALinkIsNoLongerTheStarter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	s, _ := fakeStore(t)
	path, err := s.ensure()
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatal(err)
	}
	if s.is(path) || s.is(elsewhere) {
		t.Fatal("a link put in place of the starter folder passes")
	}
	if _, err := s.ensure(); err == nil {
		t.Fatal("ensure accepted a link in place of the starter folder")
	}
}

func TestStarterNeedsGitAndLeavesNothingWhenGitFails(t *testing.T) {
	s, home := fakeStore(t)
	s.gitInit = func(string) error { return errors.New("boom") }
	if _, err := s.ensure(); err == nil {
		t.Fatal("a failed git init was accepted")
	}
	if _, err := os.Stat(filepath.Join(home, "Odea", "first-thread")); err == nil {
		t.Fatal("a half-made folder was left behind")
	}
	if _, err := os.Stat(s.statePath); err == nil {
		t.Fatal("a failed creation was recorded")
	}
	s.hasGit = func() bool { return false }
	if s.supported() {
		t.Fatal("supported without git")
	}
	if _, err := s.ensure(); err == nil {
		t.Fatal("ensure without git")
	}
}

func TestStarterJudgesAcceptOnlyTheExactFolder(t *testing.T) {
	s, home := fakeStore(t)
	c := &Connector{StarterState: s.statePath}
	c.starterOnce.Do(func() {})
	c.starter = s
	path, err := s.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if !c.TrustForLaunch(path) || !c.ApprovedForLaunch(path) {
		t.Fatal("the starter folder is not trusted by the launch judges")
	}
	for _, other := range []string{home, filepath.Dir(path), filepath.Join(path, "x"), t.TempDir()} {
		if c.TrustForLaunch(other) || c.ApprovedForLaunch(other) {
			t.Errorf("%s passes the launch judges", other)
		}
	}
	// The plain judges are untouched: the starter folder is not under a confirmed root.
	if c.UnderConfirmedRoot(path) || c.RepositoryApproved(path) {
		t.Fatal("the plain judges accept the starter folder")
	}
	// No starter store (a connector without a record file): nothing passes.
	plain := &Connector{}
	if plain.TrustForLaunch(path) || plain.ApprovedForLaunch(path) || plain.StarterSupported() {
		t.Fatal("a connector without a starter store accepts the starter folder")
	}
}

func TestStarterDeclaredAsLaunchMode(t *testing.T) {
	s, _ := fakeStore(t)
	if !s.supported() {
		t.Fatal("not supported with git and a home")
	}
	if StarterMode != "starter" {
		t.Fatalf("the declared mode is %q: the server reads it by this value", StarterMode)
	}
}

func TestDiscoveryNeverOffersTheStarterFolder(t *testing.T) {
	s, home := fakeStore(t)
	c := &Connector{StarterState: s.statePath}
	c.starterOnce.Do(func() {})
	c.starter = s
	path, err := s.ensure()
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "work", "app")
	lines := []machine.Row{
		{Name: "first-thread", Path: path, Source: "session"},
		{Name: "app", Path: project, Source: "session"},
	}
	got := c.withoutStarter(lines)
	if len(got) != 1 || got[0].Path != project {
		t.Fatalf("lines = %v; want only the project", got)
	}
	if len(c.withoutStarter(lines[:1])) != 0 {
		t.Fatal("the starter folder alone must leave an empty list")
	}
	plain := &Connector{}
	if len(plain.withoutStarter(lines)) != 2 {
		t.Fatal("a connector without a starter store must keep every line")
	}
}
