package claude

import (
	"path/filepath"
	"reflect"
	"testing"
)

// A message waiting on the machine only enters (the acknowledgement only goes
// out) at the successful end of the turn that carried it; arriving during a turn,
// it waits for the next one, and the turn in progress is visible.
func TestInputsAtTurnEnd(t *testing.T) {
	b := newBench(t)
	key := "cse_270EnTrEe"
	b.known("job1", key, t.TempDir())
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("premier", map[string]any{"id": 42}); err != nil {
		t.Fatal(err)
	}
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("en attente, déjà entré : %v", e)
	}
	if _, _, ok := l.CurrentTurn(); ok {
		t.Fatal("tour en cours avant tout réveil")
	}
	b.c.drive(l) // turn 1 carries 42
	if _, _, ok := l.CurrentTurn(); !ok {
		t.Fatal("tour de reprise vivant non vu")
	}
	if err := l.Deliver("second", map[string]any{"id": 43}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l) // live turn: nothing moves
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("pendant le tour, déjà entré : %v", e)
	}
	b.finish(b.last(), true)
	b.c.drive(l) // end of turn 1, turn 2 starts with 43
	if e := l.Entered(); !reflect.DeepEqual(e, []string{"42"}) {
		t.Fatalf("fin du tour 1 : %v, attendu [42]", e)
	}
	b.finish(b.last(), false)
	b.c.drive(l) // turn 2 fails: 43 goes back to waiting, not entered
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("tour en échec, entré quand même : %v", e)
	}
}
