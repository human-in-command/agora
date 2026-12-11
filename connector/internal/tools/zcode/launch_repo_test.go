package zcode

import (
	"errors"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

// fakeRepo: test directories (t.TempDir) count as repositories.
func fakeRepo(d string) string { return d }

// like Claude Code, ZCode is not spawned outside a git repository (observed on a
// Windows machine: C:\Users\clara) — refusal at spawn, no conversation created, no
// engine started.
func TestLaunchRefusedOutsideGitRepo(t *testing.T) {
	z := &ZCode{machine: &simulatedMachine{}, launchedList: map[string]*launchedConversation{}, Journal: func(string) {},
		gitRoot: func(string) string { return "" }}
	folder := t.TempDir()
	_, err := z.Launch(contract.Launch{Folder: folder, Instruction: "Accueil", Binary: "/x/zcode"})
	var refusal *contract.Refusal
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "never run ZCode outside a git project") || !strings.Contains(err.Error(), folder) {
		t.Fatalf("erreur : %v", err)
	}
	if len(z.launchedList) != 0 {
		t.Fatalf("conversation créée : %v", z.launchedList)
	}
}

// tickedProject: every project of the test is ticked in Agora.
func tickedProject(string) bool { return true }

// A project unticked in Agora is refused, no conversation created.
func TestLaunchFollowsProjectApproval(t *testing.T) {
	z, _ := outageBench(t)
	for name, checked := range map[string]func(string) bool{
		"no judge": nil,
		"unticked": func(string) bool { return false },
	} {
		z.WireApproval(checked)
		_, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "Hello", Binary: "/x/zcode"})
		var refusal *contract.Refusal
		if !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Reason, contract.RefusalRepositoryNotApproved) {
			t.Fatalf("%s: %v", name, err)
		}
		if len(z.launchedList) != 0 {
			t.Fatalf("%s: conversation created: %v", name, z.launchedList)
		}
	}
}

// In a git repository, the spawn passes the guard (here it fails further on:
// holding does not start — the failure is not the refusal).
func TestLaunchInGitRepoPassesGuard(t *testing.T) {
	z, _ := outageBench(t)
	_, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "Accueil", Binary: "/x/zcode"})
	var refusal *contract.Refusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("attendu l'échec de la tenue, pas un refus : %v", err)
	}
}
