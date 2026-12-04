package claude

// The case observed on a real session: delivered without a mode attestation,
// Claude Code holds every message for approval (a background session never sees
// it) and the connector counted it as "dropped". Here: the refusal to deliver
// without attestation, the attestation from what the connector knows (spawn,
// transcript), and the arrival confirmation.

import (
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
)

// The resume default is not a fact: a conversation merely linked by a silent
// hook shim does not make the table attest "bypass".
func TestResumeDefaultIsNotAFact(t *testing.T) {
	b := newBench(t)
	key := "cse_384reliee"
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	l.Refresh(contract.Signal{Cwd: "/tmp/mondepot", PID: 55, WithPID: true})
	b.c.lmu.Lock()
	r := b.c.byKey(key)
	seenMode, mode := r.SeenMode, r.Mode
	b.c.lmu.Unlock()
	if seenMode || mode != "bypassPermissions" {
		t.Errorf("reliée muette : mode_vu=%v mode=%q (le défaut de reprise ne doit pas être un fait)", seenMode, mode)
	}
	if m := b.c.knownMode(key); m != "" {
		t.Errorf("modeConnu d'une conversation sans fait : %q", m)
	}
	// a signal that attests makes it a fact
	l.Refresh(contract.Signal{Cwd: "/tmp/mondepot", PID: 55, WithPID: true, Mode: "prompting"})
	if m := b.c.knownMode(key); m != "prompting" {
		t.Errorf("modeConnu après signal attesté : %q", m)
	}
}
