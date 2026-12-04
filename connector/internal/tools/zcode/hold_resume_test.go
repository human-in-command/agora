package zcode

// Automatic resume: on a resumable failure — stream cut (the engine's "retryable"),
// engine gone in the middle of a turn — neither the conversation is closed nor its
// engine cut; the holding resumes (resume), replays the messages, spaces out at each
// failure, and ABANDONS after maxResumeAttempts: its reason given to the deliverer by
// the polling, which detaches the session with it — the thread sees it. FAKE engine,
// simulated cuts.

import (
	"errors"
	"testing"
	"time"
)

func TestResumePossible(t *testing.T) {
	yes := []error{
		// the cut observed on a Windows machine: the engine says retryable
		&errTurn{payload: map[string]any{"error": map[string]any{
			"message": "other side closed", "retryable": true}}},
		errors.New("moteur parti en plein tour"),
		errors.New("sentinelle : moteur parti pendant session/send"),
		errors.New("envoi refusé (test)"), // without a hint: resumable, bounded
	}
	no := []error{
		&errTurn{payload: map[string]any{"error": map[string]any{
			"message": "bad credentials", "retryable": false}}},
		errors.New("sentinelle : session/send → 401 Unauthorized"),
		errors.New("account push: sentinel: authentication unavailable (no key)"),
		errors.New("sentinelle : session/setModel → unknown model: provider/inconnu"),
		errors.New("sentinelle : session/create → Invalid request: mode is required"),
		nil,
	}
	for _, err := range yes {
		if !resumePossible(err) {
			t.Fatalf("reprisable attendu : %v", err)
		}
	}
	for _, err := range no {
		if resumePossible(err) {
			t.Fatalf("non reprisable attendu : %v", err)
		}
	}
}

func TestResumePause(t *testing.T) {
	expectedSet := []time.Duration{failurePause, time.Minute, 5 * time.Minute}
	for i, a := range expectedSet {
		if p := resumePause(i + 1); p != a {
			t.Fatalf("recul %d : %s, attendu %s", i+1, p, a)
		}
	}
	if p := resumePause(0); p != failurePause {
		t.Fatalf("recul 0 : %s, attendu %s", p, failurePause)
	}
	if p := resumePause(99); p != 5*time.Minute {
		t.Fatalf("recul 99 : %s, attendu 5m0s", p)
	}
}

// The resume gives up on its own: 3 resumable failures, spaced and logged; on the
// 4th, the conversation is abandoned — session closed, engine cut, reason kept,
// messages intact in the box.
func TestAutoResumeBoundedReasonedAbandon(t *testing.T) {
	fake := newFakeEngine()
	fake.sendFailure = true
	z, l, r := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write
	depositMessage(t, l.unread, "Réponds juste : REPRISE")
	for i := 1; i <= maxResumeAttempts; i++ {
		z.handleHold(r, l)
		z.lmu.Lock()
		abandonedOne, trials := r.Abandoned, r.resumeAttempts
		z.lmu.Unlock()
		if abandonedOne {
			t.Fatalf("essai %d : pas encore d'abandon", i)
		}
		if trials != i {
			t.Fatalf("essai %d compté : %d", i, trials)
		}
		if account(l.unread) != 1 {
			t.Fatalf("essai %d : le message est gardé dans la boîte", i)
		}
		if fake.a("session/close") || fake.closed {
			t.Fatalf("essai %d : session et moteur restent à la reprise", i)
		}
		expected := resumePause(i)
		d := time.Until(r.nextTry)
		if d > expected || d < expected-2*time.Second {
			t.Fatalf("essai %d : recul %s, attendu ~%s", i, d, expected)
		}
		if n := j.with("resuming in"); n != i {
			t.Fatalf("essai %d : le recul se dit au journal : %v", i, j.lines)
		}
		r.nextTry = time.Time{}
	}
	z.handleHold(r, l) // the 4th failure: abandonment
	z.lmu.Lock()
	abandonedOne, pattern, finished := r.Abandoned, r.AbandonReason, r.Terminated
	z.lmu.Unlock()
	if !abandonedOne || pattern == "" || !finished {
		t.Fatalf("abandon : %v %q %v", abandonedOne, pattern, finished)
	}
	if !fake.a("session/close") || !fake.closed {
		t.Fatal("l'abandon ferme la session et coupe le moteur")
	}
	if n := j.with("resume abandoned"); n != 1 {
		t.Fatalf("l'abandon se voit au journal : %v", j.lines)
	}
	if account(l.unread) != 1 {
		t.Fatal("l'abandon garde le message dans la boîte")
	}
}

// the structural guard: the life of a spawned conversation is judged from the table of
// spawned ones — never from the ZCode database (absent here: the former polling would
// have read "gone from ZCode" there and detached the session, killing the watch that
// carries the retry).
func TestPulseLaunchedConversationJudgedByTable(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	// in resume pause (resumable failure, engine alive or not): ALIVE
	z.lmu.Lock()
	r.Hold = false
	r.nextTry = time.Now().Add(time.Minute)
	z.lmu.Unlock()
	if ok, why, end := l.Pulse(); !ok || end {
		t.Fatalf("en pause de reprise : vivante, la veille reste debout (%v %q %v)", ok, why, end)
	}
	// abandoned: the reason goes to the detachment (endDecided=false — the deliverer
	// detaches and the server says so in the threads)
	z.lmu.Lock()
	r.nextTry = time.Time{}
	r.Abandoned, r.AbandonReason = true, "reprise abandonnée (test) : coupure"
	z.lmu.Unlock()
	if ok, why, end := l.Pulse(); ok || end || why != "reprise abandonnée (test) : coupure" {
		t.Fatalf("abandonnée : (%v %q %v)", ok, why, end)
	}
	// ended: end decided by the action, no detachment here
	z.lmu.Lock()
	r.Abandoned, r.AbandonReason, r.Terminated = false, "", true
	z.lmu.Unlock()
	if ok, why, end := l.Pulse(); ok || !end {
		t.Fatalf("terminée : (%v %q %v)", ok, why, end)
	}
}

// Abandonment is persisted: a restart of the connector does not resurrect the
// conversation (Abandoned travels in zcode-lancees.json).
func TestAbandonPersisted(t *testing.T) {
	z, _, r := holdBench(t, newFakeEngine())
	z.lmu.Lock()
	r.Abandoned, r.AbandonReason, r.Terminated = true, "reprise abandonnée (test)", true
	z.persist()
	z.lmu.Unlock()
	nc := &ZCode{launchedList: map[string]*launchedConversation{}, stateDir: z.stateDir}
	nc.loadLaunched()
	rereadOne := nc.launchedByKey(r.Key)
	if rereadOne == nil || !rereadOne.Abandoned || rereadOne.AbandonReason != "reprise abandonnée (test)" {
		t.Fatalf("abandon relu : %+v", rereadOne)
	}
}

// ending a sibling conversation while another conversation of the same directory is
// in pause before retry (`Hold == false`, `!Terminated`, `!Abandoned`) must not cut
// the shared engine; the engine only closes when the last active conversation of the
// directory is ended in turn.
func TestCloseIfUselessKeepsSiblingInRetryPause(t *testing.T) {
	fake := newFakeEngine()
	z, _, rA := holdBench(t, fake)
	if _, _, err := z.startHold(rA); err != nil {
		t.Fatalf("demarrerTenue(rA) : %v", err)
	}
	rB := &launchedConversation{Job: "job-soeur", Key: "sess_soeur", Folder: rA.Folder, Hold: true}
	z.lmu.Lock()
	z.launchedList[rB.Job] = rB
	// rA is in pause before retry (holdFailure / waitTurnEnd): Hold=false but still active.
	rA.Hold = false
	rA.nextTry = time.Now().Add(time.Minute)
	z.lmu.Unlock()

	if _, err := z.Terminate(map[string]any{"job": rB.Job, "session_key": rB.Key}); err != nil {
		t.Fatalf("Terminer(rB) : %v", err)
	}
	if fake.closed {
		t.Fatal("le moteur partagé ne doit pas être coupé tant que rA attend son réessai")
	}
	if _, err := z.Terminate(map[string]any{"job": rA.Job, "session_key": rA.Key}); err != nil {
		t.Fatalf("Terminer(rA) : %v", err)
	}
	if !fake.closed {
		t.Fatal("le moteur partagé doit être coupé une fois la dernière conversation active terminée")
	}
}
