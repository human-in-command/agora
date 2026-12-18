package claude

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// Claude Code only spawns, and only receives the trust of a directory, in a
// repository ticked in Odea; otherwise refusal before anything:
// ~/.claude.json is not touched, no claude starts.
func TestLaunchUncheckedRepositoryRefused(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	f := filepath.Join(d, ".claude.json")
	before := "{\n  \"projects\": {}\n}"
	if err := os.WriteFile(f, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(d, "depot")
	outsideGit := filepath.Join(d, "ailleurs")
	for _, x := range []string{filepath.Join(repo, "sous"), outsideGit} {
		if err := os.MkdirAll(x, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := New(machine.LocalePath(), nil, nil)
	// no process: neither a unit outside the service nor the CLI
	c.offService = nil
	c.runCmd = func([]string, string, []string, time.Duration) (int, string, string, error) {
		return 0, "", "", errors.New("aucune CLI dans l'essai")
	}
	c.gitRoot = func(x string) string {
		if strings.HasPrefix(x, repo) {
			return repo
		}
		return ""
	}
	launch := func(folder string) error {
		_, err := c.Launch(contract.Launch{Folder: folder, Name: "n", Instruction: "Accueil", Permission: "bypassPermissions",
			Binary: "/nulle/part/claude"})
		return err
	}
	var judges []string
	for name, cases := range map[string]struct {
		checked func(string) bool
		folder  string
		text    string
	}{
		"décoché":            {func(x string) bool { judges = append(judges, x); return false }, filepath.Join(repo, "sous"), contract.RefusalRepositoryNotApproved},
		"sans juge":          {nil, repo, contract.RefusalRepositoryNotApproved},
		"hors git non coché": {func(x string) bool { return x == repo }, outsideGit, contract.RefusalRepositoryNotApproved},
	} {
		c.WireApproval(cases.checked)
		var r *contract.Refusal
		if err := launch(cases.folder); !errors.As(err, &r) || !strings.Contains(r.Reason, cases.text) {
			t.Fatalf("%s : %v", name, err)
		}
		if b, _ := os.ReadFile(f); string(b) != before {
			t.Fatalf("%s : ~/.claude.json touché par un lancement refusé :\n%s", name, b)
		}
	}
	if len(judges) != 1 || judges[0] != repo {
		t.Fatalf("le dépôt jugé est la racine git : %q", judges)
	}
	// ticked: approved for Claude Code, then `claude --bg` fails (no CLI)
	c.WireApproval(func(x string) bool { return x == repo })
	var e *contract.Failure
	if err := launch(repo); !errors.As(err, &e) {
		t.Fatalf("coché : %v", err)
	}
	if !IsApproved(repo, Projects(f)) {
		t.Fatal("coché : dossier approuvé pour Claude Code")
	}
	// a plain folder (outside git) the owner ticked launches like any project
	c.WireApproval(func(x string) bool { return x == outsideGit })
	var refusal *contract.Refusal
	if err := launch(outsideGit); errors.As(err, &refusal) {
		t.Fatalf("dossier hors git coché : refusé : %v", err)
	}
}

// Discovery counts "to approve" from the tick box, not from Claude Code's trust
// file (only re-read for the initial state: ClaudeTrust).
func TestApprovalJudgeFollowsCheckbox(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	f := filepath.Join(d, ".claude.json")
	if err := os.WriteFile(f, []byte(`{"projects": {"/h/a": {"hasTrustDialogAccepted": true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(machine.LocalePath(), nil, nil)
	if c.ApprovalJudge()("/h/a") {
		t.Fatal("sans case : à approuver, même si Claude Code lui fait confiance")
	}
	if !c.ClaudeTrust()("/h/a") || c.ClaudeTrust()("/h/b") {
		t.Fatal("ConfianceDeClaude lit le fichier de Claude Code")
	}
	c.WireApproval(func(x string) bool { return x == "/h/b" })
	if !c.ApprovalJudge()("/h/b") || c.ApprovalJudge()("/h/a") {
		t.Fatal("la case fait foi")
	}
}
