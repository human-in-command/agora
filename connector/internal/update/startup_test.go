package update

import (
	"testing"
	"time"
)

func TestAtStartup(t *testing.T) {
	t0 := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	e := State{Trial: "0.2.0", Previous: "0.1.0", Since: t0}

	// Outside a trial, or trial ready, or another version: nothing.
	for _, x := range []struct {
		e State
		v string
	}{{State{}, "0.2.0"}, {State{Trial: "0.2.0", Ready: true, Since: t0}, "0.2.0"}, {e, "0.1.0"}} {
		if e2, rev := AtStartup(x.e, x.v, t0.Add(time.Hour)); rev || len(e2.Startups) != 0 {
			t.Fatalf("%+v %s : compté ou retour", x.e, x.v)
		}
	}

	// First start, right after the installation: keep.
	e, rev := AtStartup(e, "0.2.0", t0.Add(2*time.Second))
	if rev || len(e.Startups) != 1 {
		t.Fatalf("premier démarrage : retour=%v, %d démarrages", rev, len(e.Startups))
	}
	// Quick restarts (crashes): MaxCrashes+1 starts in 5 min → rollback.
	for i := 2; i <= MaxCrashes; i++ {
		e, rev = AtStartup(e, "0.2.0", t0.Add(time.Duration(i)*10*time.Second))
		if rev {
			t.Fatalf("démarrage %d : retour trop tôt", i)
		}
	}
	if _, rev = AtStartup(e, "0.2.0", t0.Add(50*time.Second)); !rev {
		t.Fatal("ChutesMax chutes puis une relance : le retour est attendu")
	}

	// A previous life not ready within ReadyTimeout: rollback at the next
	// start.
	e2 := State{Trial: "0.2.0", Since: t0}
	if _, rev := AtStartup(e2, "0.2.0", t0.Add(ReadyTimeout+time.Second)); !rev {
		t.Fatal("pas prête en DelaiPrete : le retour est attendu")
	}
	// Old starts (outside the window) no longer count.
	e3 := State{Trial: "0.2.0", Since: t0.Add(time.Hour), Startups: []time.Time{t0, t0, t0}}
	if e4, rev := AtStartup(e3, "0.2.0", t0.Add(time.Hour+time.Second)); rev || len(e4.Startups) != 1 {
		t.Fatalf("démarrages hors fenêtre comptés : %d, retour=%v", len(e4.Startups), rev)
	}
}
