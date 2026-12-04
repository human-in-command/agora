package cursor

import (
	"testing"
)

func TestTurnTail(t *testing.T) {
	if turnTail(12, "100", "100", true) != followTurn {
		t.Fatal("pid vivant, même heure : on le suit")
	}
	if turnTail(12, "100", "999", true) != readTurn {
		t.Fatal("pid recyclé : on lit le fichier, sans suivre")
	}
	if turnTail(12, "100", "", false) != readTurn {
		t.Fatal("pid mort : on lit le fichier")
	}
	if turnTail(12, "", "100", true) != readTurn {
		t.Fatal("heure inconnue : on ne suit pas")
	}
	if turnTail(0, "100", "100", true) != turnMissing {
		t.Fatal("pas de pid : rien à reprendre")
	}
}
