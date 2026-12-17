package cursor

import (
	"agora/connector/internal/tools/turnspine"
	"testing"
)

func TestTurnTail(t *testing.T) {
	if turnspine.TurnTail(12, "100", "100", true) != turnspine.FollowTurn {
		t.Fatal("pid vivant, même heure : on le suit")
	}
	if turnspine.TurnTail(12, "100", "999", true) != turnspine.ReadTurn {
		t.Fatal("pid recyclé : on lit le fichier, sans suivre")
	}
	if turnspine.TurnTail(12, "100", "", false) != turnspine.ReadTurn {
		t.Fatal("pid mort : on lit le fichier")
	}
	if turnspine.TurnTail(12, "", "100", true) != turnspine.ReadTurn {
		t.Fatal("heure inconnue : on ne suit pas")
	}
	if turnspine.TurnTail(0, "100", "100", true) != turnspine.TurnMissing {
		t.Fatal("pas de pid : rien à reprendre")
	}
}
