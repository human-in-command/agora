package update

// The update waits for the end of the turns in flight before restarting the
// service — simulated clock (no real wait).

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type waitBench struct {
	elapsed      time.Duration
	pauses       int
	lines        []string
	inFlightDays func(elapsed time.Duration) []string
	calls        int
	restart      bool
}

func (b *waitBench) inFlight() []string { b.calls++; return b.inFlightDays(b.elapsed) }
func (b *waitBench) sleep(d time.Duration) {
	b.pauses++
	b.elapsed += d
}
func (b *waitBench) journal(l string) { b.lines = append(b.lines, l) }

// awaitAndRestart: the sequence of the update — wait, then restart (here:
// note the restart and what is still in flight at that moment).
func (b *waitBench) awaitAndRestart() (force bool, inFlightAtRestart []string) {
	force = AwaitTurns(b.inFlight, MaxTurnsWait, TurnsWaitStep, b.sleep, b.journal)
	b.restart = true
	return force, b.inFlightDays(b.elapsed)
}

// Positive proof: a turn in flight → the update waits; once the turn is done
// → it restarts, with no turn cut. (The wait is bounded to 60 s — here the
// turn ends at 30 s.)
func TestAwaitTurnsUntilEnd(t *testing.T) {
	b := &waitBench{inFlightDays: func(e time.Duration) []string {
		if e < 30*time.Second {
			return []string{"conversation tenue sess_x"}
		}
		return nil
	}}
	force, remaining := b.awaitAndRestart()
	if force || len(remaining) != 0 {
		t.Fatalf("relance après la fin du tour : force=%v, encore en vol %v", force, remaining)
	}
	if b.elapsed != 30*time.Second || b.pauses != int(30*time.Second/TurnsWaitStep) {
		t.Fatalf("attente : %s en %d pauses", b.elapsed, b.pauses)
	}
	if len(b.lines) != 2 || !strings.Contains(b.lines[0], "restart deferred") ||
		!strings.Contains(b.lines[0], "sess_x") || !strings.Contains(b.lines[1], "no turns in flight after 30s") {
		t.Fatalf("journal : %q", b.lines)
	}
}

// Delay exceeded: the update restarts anyway, and logs it.
func TestAwaitTurnsTimeout(t *testing.T) {
	b := &waitBench{inFlightDays: func(time.Duration) []string {
		return []string{"conversation tenue sess_y"}
	}}
	force, remaining := b.awaitAndRestart()
	if !force || !b.restart || len(remaining) != 1 {
		t.Fatalf("délai dépassé : force=%v relance=%v", force, b.restart)
	}
	if b.elapsed != MaxTurnsWait {
		t.Fatalf("attente bornée à %s : %s", MaxTurnsWait, b.elapsed)
	}
	der := b.lines[len(b.lines)-1]
	exceeded := fmt.Sprintf("%s timeout reached", MaxTurnsWait)
	if !strings.Contains(der, exceeded) || !strings.Contains(der, "restarting anyway") ||
		!strings.Contains(der, "sess_y") {
		t.Fatalf("journal : %q", b.lines)
	}
}

// Negative proof: without a turn in flight, no wait — neither pause, nor
// line.
func TestAwaitTurnsWithoutTurn(t *testing.T) {
	b := &waitBench{inFlightDays: func(time.Duration) []string { return nil }}
	force, _ := b.awaitAndRestart()
	if force || b.pauses != 0 || b.elapsed != 0 || len(b.lines) != 0 || b.calls != 1 || !b.restart {
		t.Fatalf("aucune attente attendue : force=%v pauses=%d lignes=%q appels=%d", force, b.pauses, b.lines, b.calls)
	}
}

// --forcer: the cut turns are named; without a turn, nothing is said.
func TestForceTurns(t *testing.T) {
	var lines []string
	j := func(l string) { lines = append(lines, l) }
	if !ForceTurns(func() []string { return []string{"conversation tenue sess_a", "tour sess_b"} }, j) {
		t.Fatal("des tours en vol : vrai attendu")
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "restarting immediately") || !strings.Contains(lines[0], "2 turn(s)") ||
		!strings.Contains(lines[0], "sess_a") || !strings.Contains(lines[0], "sess_b") {
		t.Fatalf("journal : %q", lines)
	}
	lines = nil
	if ForceTurns(func() []string { return nil }, j) || len(lines) != 0 {
		t.Fatalf("aucun tour : faux et silence attendus, %q", lines)
	}
}

// WithoutTurnOf: the first defect of the drain — the calling session's turn
// leaves the awaited list (ZCode and Cursor designations), the others
// remain; key missing or empty: the list as is.
func TestWithoutTurnOf(t *testing.T) {
	turns := []string{"conversation tenue sess_autre", "conversation tenue sess_appelante", "tour cursor-agent job-12"}
	filters, yes := WithoutTurnOf(turns, "sess_appelante")
	if !yes || len(filters) != 2 || filters[0] != "conversation tenue sess_autre" || filters[1] != "tour cursor-agent job-12" {
		t.Fatalf("le tour appelant doit sortir, les autres rester : %v (exclu=%v)", filters, yes)
	}
	if sameOnes, yes := WithoutTurnOf(turns, "sess_absente"); yes || len(sameOnes) != 3 {
		t.Fatalf("clé absente : la liste reste : %v (exclu=%v)", sameOnes, yes)
	}
	if all, yes := WithoutTurnOf(turns, ""); yes || len(all) != 3 {
		t.Fatalf("sans clé (terminal) : la liste reste : %v (exclu=%v)", all, yes)
	}
	// a key cannot be caught in the middle of a designation: the prefix of
	// another key excludes nothing.
	if _, yes := WithoutTurnOf([]string{"conversation tenue sess_a_b"}, "sess_a"); yes {
		t.Fatal("une clé doit matcher une désignation entière, pas un préfixe")
	}
}
