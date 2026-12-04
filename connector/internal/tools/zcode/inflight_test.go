package zcode

// the turns in flight (which the update waits for), the welcome instruction never
// lost, the persisted plan suspension. FAKE engine — never the real binary.

import (
	"os"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

var _ contract.TurnsInFlight = (*ZCode)(nil)

// The plan suspension survives a restart of the connector — no attempt before the
// resume time. Negative proofs: an expired suspension is not re-read; without a
// file, nothing.
func TestPlanPersisted(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	resumed := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	if !z.observePlan(planError(resumed)) {
		t.Fatal("forfait constaté")
	}
	// "restart": a new ZCode on the same state directory
	fake2 := newFakeEngine()
	z2, l2, _ := holdBench(t, fake2)
	z2.stateDir = z.stateDir
	z2.loadPlan()
	if !z2.planUntil.Equal(resumed) {
		t.Fatalf("relu : %v, attendu %v", z2.planUntil, resumed)
	}
	depositMessage(t, l2.unread, "Réponds juste : APRÈS REDÉMARRAGE")
	z2.drive(l2)
	if fake2.a("session/send") || account(l2.unread) != 1 {
		t.Fatal("après le redémarrage, aucun essai avant la reprise ; le message attend")
	}
	// the conversation table stays a JSON array (readable by the previous version)
	z.lmu.Lock()
	z.persist()
	z.lmu.Unlock()
	if b, err := os.ReadFile(z.launchedPath()); err != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), "[") {
		t.Fatalf("table des conversations : %q %v", b, err)
	}

	// negative proof: expired suspension
	z.lmu.Lock()
	z.planUntil = time.Now().Add(-time.Minute)
	z.persistPlan()
	z.lmu.Unlock()
	z3, _, _ := holdBench(t, newFakeEngine())
	z3.stateDir = z.stateDir
	z3.loadPlan()
	if !z3.planUntil.IsZero() {
		t.Fatalf("une suspension échue n'est pas relue : %v", z3.planUntil)
	}
	// negative proof: no file
	z4, _, _ := holdBench(t, newFakeEngine())
	z4.loadPlan()
	if !z4.planUntil.IsZero() {
		t.Fatal("sans fichier, aucune suspension")
	}
}
