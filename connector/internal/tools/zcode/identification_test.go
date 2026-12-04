package zcode

import "testing"

// engineWithPID: a fake engine that knows its process, like the client.
type engineWithPID struct {
	*fakeEngine
	pid int
}

func (m engineWithPID) PID() int { return m.pid }

// the pid of a held engine designates the conversation whose turn is in flight —
// only one; with two, none (no guessing); an engine without a known pid or without
// a turn, nothing.
func TestProcessSessionsHeld(t *testing.T) {
	z := &ZCode{}
	alone := &heldEngine{m: engineWithPID{newFakeEngine(), 101}, ends: map[string]chan string{"sess_a": nil}}
	two := &heldEngine{m: engineWithPID{newFakeEngine(), 102},
		ends: map[string]chan string{"sess_b": nil, "sess_c": nil}}
	idleness := &heldEngine{m: engineWithPID{newFakeEngine(), 103}, ends: map[string]chan string{}}
	withoutPID := &heldEngine{m: newFakeEngine(), ends: map[string]chan string{"sess_d": nil}}
	z.holding.byFolder = map[string]*heldEngine{"/a": alone, "/b": two, "/c": idleness, "/d": withoutPID}
	got := z.ProcessSessions()
	if len(got) != 1 || got[101] != "sess_a" {
		t.Fatalf("attendu {101: sess_a}, obtenu %v", got)
	}
}

// as soon as two active conversations (!Terminated && !Abandoned) share the same
// directory, ProcessSessions must never attribute the engine's PID to the only
// session with a connector turn in mt.fins (the sibling may run on its own on a Bash
// run_in_background). Once the sibling is ended or abandoned, the sole survivor gets
// the PID fallback back.
func TestProcessSessionsSharedEngine(t *testing.T) {
	mt := &heldEngine{m: engineWithPID{newFakeEngine(), 935083},
		ends: map[string]chan string{"sess_hagol": nil}}
	z := &ZCode{
		launchedList: map[string]*launchedConversation{
			"j1": {Job: "j1", Key: "sess_befib", Folder: "/tactique", Hold: true},
			"j2": {Job: "j2", Key: "sess_hagol", Folder: "/tactique", Hold: true},
		},
		holding: holding{byFolder: map[string]*heldEngine{"/tactique": mt}},
	}
	if got := z.ProcessSessions(); len(got) != 0 {
		t.Fatalf("deux conversations actives sur le même dossier : attendu {}, obtenu %v", got)
	}

	// Even while a sibling is being created (Key still empty), the engine is already shared.
	z.launchedList["j1"].Key = ""
	if got := z.ProcessSessions(); len(got) != 0 {
		t.Fatalf("sœur en cours de création sur le même dossier : attendu {}, obtenu %v", got)
	}

	// Once the sibling is ended, the only active conversation gets the PID fallback back.
	z.launchedList["j1"].Key = "sess_befib"
	z.launchedList["j1"].Terminated = true
	if got := z.ProcessSessions(); len(got) != 1 || got[935083] != "sess_hagol" {
		t.Fatalf("sœur terminée : attendu {935083: sess_hagol}, obtenu %v", got)
	}
}
