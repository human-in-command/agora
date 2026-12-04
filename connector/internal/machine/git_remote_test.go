package machine

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNormalizeRemote(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://user:secret@forge.example.org:8443/Owner/Repo.git", "forge.example.org/owner/repo"},
		{"http://token@192.0.2.10:3000/org/app.git", "192.0.2.10/org/app"},
		{"ssh://git@192.0.2.10:7831/Owner/Sub/App.git", "192.0.2.10/owner/sub/app"},
		{"git@forge.example.org:Owner/Repo.git", "forge.example.org/owner/repo"},
		{"forge.example.org/owner/repo", "forge.example.org/owner/repo"},
		{"git://github.com/org/project.git", "github.com/org/project"},
		// Local paths and invalid URLs must return empty string (never leak credentials or local paths).
		{"/home/dev/repo", ""},
		{"file:///home/dev/repo.git", ""},
		{"../sibling.git", ""},
		{"~/repo.git", ""},
		{`C:\Users\dev\repo`, ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeRemote(tc.in); got != tc.want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSelectPrimaryRemoteWithoutAssumingOrigin(t *testing.T) {
	// Single remote named `forge` (no `origin` at all).
	name, url := SelectPrimaryRemote(nil, "main", nil, map[string]string{
		"forge": "ssh://git@forge.example.org:7831/owner/alpha.git",
	})
	if name != "forge" || url != "ssh://git@forge.example.org:7831/owner/alpha.git" {
		t.Fatalf("sole forge remote: got (%q, %q)", name, url)
	}

	// Multiple remotes (`forge` and `github`), `main` tracks `forge`, even when on a feature branch.
	name, url = SelectPrimaryRemote(
		map[string]string{"main": "forge", "feat/x": ""},
		"feat/x",
		map[string]string{"github": "main"},
		map[string]string{
			"forge":  "git@forge.example.org:owner/alpha.git",
			"github": "https://user:pass@github.com/owner/alpha.git",
		},
	)
	if name != "forge" || NormalizeRemote(url) != "forge.example.org/owner/alpha" {
		t.Fatalf("main tracking forge: got (%q, %q)", name, url)
	}

	// Remote HEAD symref wins when no branch tracking is configured.
	name, _ = SelectPrimaryRemote(
		nil,
		"detached",
		map[string]string{"upstream": "main"},
		map[string]string{
			"mirror":   "git@mirror.example.org:owner/alpha.git",
			"upstream": "git@upstream.example.org:owner/alpha.git",
		},
	)
	if name != "upstream" {
		t.Fatalf("remote HEAD symref: got %q, want upstream", name)
	}
}

func TestParseConfigAndRemoteHeads(t *testing.T) {
	remotes := ParseConfigRegexp(
		"remote.forge.url https://alice:secret@forge.example.org:8443/team/alpha.git\n"+
			"remote.backup.url git@backup.example.org:team/alpha.git\n",
		"remote.", ".url",
	)
	if len(remotes) != 2 || remotes["forge"] == "" || remotes["backup"] == "" {
		t.Fatalf("ParseConfigRegexp remotes = %v", remotes)
	}
	heads := ParseRemoteHeads(
		"refs/remotes/forge/HEAD refs/remotes/forge/trunk\n" +
			"refs/remotes/forge/trunk \n",
	)
	if heads["forge"] != "trunk" {
		t.Fatalf("ParseRemoteHeads = %v", heads)
	}
}

func TestPrimaryRemoteAndMainBranchMergedPure(t *testing.T) {
	orig := runGitFunc
	defer func() { runGitFunc = orig }()

	mainSHA := "aaa111"
	isAncestor := true
	revCount := "2"

	runGitFunc = func(_ string, _ time.Duration, args ...string) (string, error) {
		key := strings.Join(args, " ")
		switch key {
		case `config --get-regexp ^remote\..*\.url$`:
			return "remote.forge.url https://alice:topsecret@forge.example.org:8443/team/alpha.git", nil
		case `config --get-regexp ^branch\..*\.remote$`:
			return "branch.main.remote forge", nil
		case "symbolic-ref --short HEAD":
			return "feat/lot2", nil
		case "for-each-ref --format=%(refname) %(symref) refs/remotes":
			return "refs/remotes/forge/HEAD refs/remotes/forge/main", nil
		case "rev-parse --verify refs/heads/main":
			return mainSHA, nil
		case "merge-base --is-ancestor aaa111 bbb222":
			if isAncestor {
				return "", nil
			}
			return "", errors.New("not ancestor")
		case "rev-list --count aaa111..bbb222":
			return revCount, nil
		default:
			return "", errors.New("unexpected git call: " + key)
		}
	}

	if got := PrimaryRemote("/fake/wt"); got != "forge.example.org/team/alpha" {
		t.Fatalf("PrimaryRemote = %q", got)
	}
	branch, startSHA := MainBranchHead("/fake/wt")
	if branch != "main" || startSHA != "aaa111" {
		t.Fatalf("MainBranchHead = (%q, %q)", branch, startSHA)
	}

	// Unchanged main HEAD: not merged.
	if merged, _, _ := MainBranchMerged("/fake/main", branch, startSHA); merged {
		t.Fatal("expected merged=false while main SHA unchanged")
	}

	// Main advanced cleanly: merged with 2 commits.
	mainSHA = "bbb222"
	merged, mergedBranch, count := MainBranchMerged("/fake/main", branch, startSHA)
	if !merged || mergedBranch != "main" || count != 2 {
		t.Fatalf("MainBranchMerged = (%v, %q, %d), want (true, main, 2)", merged, mergedBranch, count)
	}

	// Rewritten / non-ancestor history: not counted as merged.
	isAncestor = false
	if merged, _, _ := MainBranchMerged("/fake/main", branch, startSHA); merged {
		t.Fatal("expected merged=false when startSHA is not an ancestor")
	}
}
