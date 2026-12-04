package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// When the connector restarts (an earlier version detached a session without
// attempting anything), already old messages do not make an outage: the
// no-attempt delay starts from the moment this connector sees them, not from
// their age.
func TestOldMessagesWithoutFailureNoOutage(t *testing.T) {
	b := newBench(t)
	key := "cse_05AnCiEn"
	b.known("job1", key, t.TempDir())
	d := b.c.pendingFolder(key)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	oldest := time.Now().Add(-time.Hour).UnixMilli()
	if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("%013d-agora-8.json", oldest)),
		[]byte(`{"content": "un message vieux d'une heure"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, outage := b.c.wakeInOutage(key, time.Now()); outage {
		t.Error("panne avant que le connecteur ait vu les messages")
	}
	b.c.lmu.Lock()
	b.c.byKey(key).seeWaiting(time.Now())
	b.c.lmu.Unlock()
	if _, outage := b.c.wakeInOutage(key, time.Now().Add(5*time.Minute)); outage {
		t.Error("panne sans aucun réveil tenté, sous seuilSansEssai")
	}
	if reason, outage := b.c.wakeInOutage(key, time.Now().Add(noAttemptThreshold+time.Minute)); !outage ||
		!strings.Contains(reason, "no wake-up attempted") {
		t.Errorf("au-delà de seuilSansEssai sans essai : panne (%q)", reason)
	}
}

// A vanished working directory (removed worktree) is said as is.
func TestVanishedFolderSaid(t *testing.T) {
	b := newBench(t)
	key := "cse_06DoSsIeR"
	departed := filepath.Join(t.TempDir(), "worktree-retire")
	b.known("job1", key, departed)
	l := b.delivery(key, filepath.Join(t.TempDir(), "morte.sock"))
	if err := l.Deliver("un message pour une session sans dossier", map[string]any{"id": 9}); err != nil {
		t.Fatal(err)
	}
	b.c.drive(l)
	if b.turnCount() != 0 {
		t.Fatal("aucun tour sans dossier")
	}
	old := wakeOutageThreshold
	wakeOutageThreshold = 0
	defer func() { wakeOutageThreshold = old }()
	if reason, outage := b.c.wakeInOutage(key, time.Now().Add(time.Second)); !outage || !strings.Contains(reason, "not found: "+departed) {
		t.Errorf("raison : %q", reason)
	}
}

// Observed on a real session: a long turn (16 min, a background task holding
// `claude -p` open) has just finished, piloter has not reported it yet, a message
// has been waiting for 16 min and the "seen since" dates from before the turn. It
// is not an outage: piloter restarts with the message. The outage is only
// reported after the failure of that restart, or with neither turn nor attempt.
func TestOutageDecisionLongTurnEnd(t *testing.T) {
	now := time.Now()
	end := outageState{turnNoted: true, waiting: now.Add(-16 * time.Minute), seen: now.Add(-17 * time.Minute)}
	if reason, outage := outageDecision(end, now); outage {
		t.Errorf("fin de tour avec message en attente : relancer, pas %q", reason)
	}
	failedRestart := outageState{waiting: end.waiting, reason: "tour claude --resume -p en échec",
		failure: now.Add(-wakeOutageThreshold - time.Second)}
	if reason, outage := outageDecision(failedRestart, now); !outage || reason != failedRestart.reason {
		t.Errorf("relance ratée depuis le seuil : panne (%q, %v)", reason, outage)
	}
	withoutTurn := outageState{waiting: end.waiting, seen: end.seen}
	if reason, outage := outageDecision(withoutTurn, now); !outage || reason != "no wake-up attempted" {
		t.Errorf("sans tour ni essai depuis seuilSansEssai : panne (%q, %v)", reason, outage)
	}
}
