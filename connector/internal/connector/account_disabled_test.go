package connector

import (
	"testing"
	"time"

	"agora/connector/internal/api"
)

// Disabled account, a single try every AccountBackoffS; lifted at the first
// call that is no longer refused this way.
func TestAccountOutage(t *testing.T) {
	var k accountOutage
	t0 := time.Unix(1_000_000, 0)
	refusal := api.NewRefusal(403, map[string]any{"error": "account_disabled", "why": "désactivé"})

	if k.before(t0) != nil {
		t.Fatal("sans coupure, l'appel part")
	}
	if got := k.after(t0, refusal); got != "coupe" {
		t.Fatalf("première coupure : %q", got)
	}
	if k.before(t0.Add(time.Minute)) == nil {
		t.Fatal("pendant le recul, le refus est rendu sans appel")
	}
	trial := t0.Add(AccountBackoffS * time.Second)
	if k.before(trial) != nil {
		t.Fatal("au bout du recul, un essai part")
	}
	if k.before(trial) == nil {
		t.Fatal("un seul essai à la fois")
	}
	if got := k.after(trial, &api.Unreachable{}); got != "" {
		t.Fatalf("injoignable : rien ne change (%q)", got)
	}
	if k.before(trial.Add(time.Second)) == nil {
		t.Fatal("injoignable pendant l'essai : nouveau recul")
	}
	trial = trial.Add(AccountBackoffS * time.Second)
	if k.before(trial) != nil {
		t.Fatal("deuxième essai")
	}
	if got := k.after(trial, refusal); got != "" {
		t.Fatalf("toujours désactivé : pas de nouveau journal (%q)", got)
	}
	trial = trial.Add(AccountBackoffS * time.Second)
	k.before(trial)
	if got := k.after(trial, nil); got != "reprise" {
		t.Fatalf("réactivé : %q", got)
	}
	if k.before(trial) != nil {
		t.Fatal("après la reprise, les appels partent")
	}
}
