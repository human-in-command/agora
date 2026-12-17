package installation

import (
	"testing"

	"agora/connector/internal/connector"
)

// Ticking an excluded tool again. The service still says "exclu" as long as
// it has not applied the choices; the check waits. Another reason is already
// the judgement.
func TestChoicesNotYetRead(t *testing.T) {
	excluded := "cursor-ide : lancer non (" + connector.DecisionSentence(connector.IsExcluded) + ") ; terminer non (" + connector.DecisionSentence(connector.IsExcluded) + ")"
	if !choicesNotYetRead([]string{excluded}) {
		t.Fatal("exclu : les choix ne sont pas encore appliqués")
	}
	confirm := "zcode : lancer non (" + connector.DecisionSentence(connector.ToConfirm) + ")"
	if !choicesNotYetRead([]string{confirm}) {
		t.Fatal("à confirmer : le service n'a pas encore relu")
	}
	if choicesNotYetRead([]string{"cursor-ide : lancer non (binaire cursor introuvable)"}) {
		t.Fatal("un binaire absent n'attend pas les choix")
	}
	if choicesNotYetRead([]string{"cursor-ide : lancer oui, terminer oui"}) {
		t.Fatal("déjà vérifié")
	}
	if choicesNotYetRead(nil) {
		t.Fatal("rien à attendre")
	}
}
