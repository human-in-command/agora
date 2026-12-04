package zcode

// a conversation born (or resumed) in a held engine carries the spawn mode. Without
// it, ZCode creates it in "build" and each tool waits for an approval nobody gives.
// FAKE engine.

import (
	"testing"
)

func TestResumeSetsConversationMode(t *testing.T) {
	fake := newFakeEngine()
	z, _, r := holdBench(t, fake)
	r.Mode = "yolo"
	if _, orElse, err := z.startHold(r); err != nil {
		t.Fatalf("%s : %v", orElse, err)
	}
	fake.mu.Lock()
	sm := fake.params["session/setMode"]
	fake.mu.Unlock()
	if len(sm) != 1 || sm[0]["sessionId"] != "sess_tenue" || sm[0]["mode"] != "yolo" {
		t.Fatalf("la reprise repose le mode : %v", sm)
	}
}

func TestResumeWithoutKnownModeKeepsSessionMode(t *testing.T) {
	fake := newFakeEngine()
	z, _, r := holdBench(t, fake) // adopted conversation: empty Mode
	if _, orElse, err := z.startHold(r); err != nil {
		t.Fatalf("%s : %v", orElse, err)
	}
	if fake.a("session/setMode") {
		t.Fatal("pas de mode connu : on ne l'écrase pas")
	}
}
