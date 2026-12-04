package zcode

// the refusal "A prompt is already running for this session" (observed incident:
// three attempts burned while the engine's internal turn was running): a turn is
// still running, it is a WAIT — not counted in resumeAttempts, short pause, bounded in
// time, logged. FAKE engine.

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTurnAlreadyRunning(t *testing.T) {
	yes := []error{
		errors.New("sentinelle : session/send → A prompt is already running for this session"),
		errors.New("a PROMPT is already running"),
	}
	no := []error{nil, errors.New("envoi refusé (test)"), errors.New("moteur parti en plein tour")}
	for _, err := range yes {
		if !turnAlreadyRunning(err) {
			t.Fatalf("attente attendue : %v", err)
		}
	}
	for _, err := range no {
		if turnAlreadyRunning(err) {
			t.Fatalf("pas une attente : %v", err)
		}
	}
}

// More refusals than allowed attempts: none is counted, the conversation stays alive
// (neither session closed nor engine cut), the message waits in the box; the turn
// over, the message goes out and the wait is settled.
func TestPromptAlreadyRunningWaitsWithoutPenalty(t *testing.T) {
	fake := newFakeEngine()
	fake.busy = maxResumeAttempts + 3
	z, l, r := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write
	depositMessage(t, l.unread, "Réponds juste : ATTENTE")
	for i := 1; i <= maxResumeAttempts+3; i++ {
		z.handleHold(r, l)
		z.lmu.Lock()
		abandonedOne, trials, since := r.Abandoned, r.resumeAttempts, r.busySince
		z.lmu.Unlock()
		if abandonedOne || trials != 0 || since.IsZero() {
			t.Fatalf("refus %d : attente sans pénalité (abandon=%v essais=%d depuis=%v)", i, abandonedOne, trials, since)
		}
		if account(l.unread) != 1 {
			t.Fatalf("refus %d : le message est gardé dans la boîte", i)
		}
		if fake.a("session/close") || fake.closed {
			t.Fatalf("refus %d : session et moteur restent", i)
		}
		if d := time.Until(r.nextTry); d > busyPause || d < busyPause-2*time.Second {
			t.Fatalf("refus %d : pause %s, attendu ~%s", i, d, busyPause)
		}
		if n := j.with("waiting without penalty"); n != i {
			t.Fatalf("refus %d : l'attente se dit au journal : %v", i, j.lines)
		}
		r.nextTry = time.Time{}
	}
	z.handleHold(r, l) // the turn is over: the message goes out
	z.lmu.Lock()
	turns, trials, since, abandonedOne := r.Turns, r.resumeAttempts, r.busySince, r.Abandoned
	z.lmu.Unlock()
	if abandonedOne || turns != 1 || trials != 0 || !since.IsZero() {
		t.Fatalf("tour rendu : attente soldée (abandon=%v tours=%d essais=%d depuis=%v)", abandonedOne, turns, trials, since)
	}
	if account(l.unread) != 0 {
		t.Fatal("le message est parti")
	}
}

// The wait is bounded: past maxBusyWait since the first refusal, abandonment
// with a reason (session closed, engine cut, messages kept).
func TestPromptAlreadyRunningBounded(t *testing.T) {
	fake := newFakeEngine()
	fake.busy = 99
	z, l, r := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write
	depositMessage(t, l.unread, "Réponds juste : BORNE")
	z.handleHold(r, l) // first refusal: the wait begins
	z.lmu.Lock()
	r.busySince = time.Now().Add(-maxBusyWait - time.Minute)
	r.nextTry = time.Time{}
	z.lmu.Unlock()
	z.handleHold(r, l)
	z.lmu.Lock()
	abandonedOne, pattern, finished := r.Abandoned, r.AbandonReason, r.Terminated
	z.lmu.Unlock()
	if !abandonedOne || !finished || !strings.Contains(pattern, "turn in progress after") {
		t.Fatalf("abandon motivé attendu : %v %v %q", abandonedOne, finished, pattern)
	}
	if !fake.a("session/close") || !fake.closed {
		t.Fatal("l'abandon ferme la session et coupe le moteur")
	}
	if account(l.unread) != 1 {
		t.Fatal("l'abandon garde le message dans la boîte")
	}
}

// A real failure between two refusals stays counted, and closes the wait: a new wait
// starts from zero, without inheriting the old bound.
func TestPromptAlreadyRunningThenRealFailure(t *testing.T) {
	fake := newFakeEngine()
	fake.busy = 1
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : MELANGE")
	z.handleHold(r, l)
	z.lmu.Lock()
	r.busySince = time.Now().Add(-maxBusyWait + time.Minute) // almost at the end
	r.nextTry = time.Time{}
	z.lmu.Unlock()
	fake.mu.Lock()
	fake.sendFailure = true
	fake.mu.Unlock()
	z.handleHold(r, l)
	z.lmu.Lock()
	trials, since := r.resumeAttempts, r.busySince
	z.lmu.Unlock()
	if trials != 1 || !since.IsZero() {
		t.Fatalf("vrai échec compté, attente close : essais=%d depuis=%v", trials, since)
	}
}
