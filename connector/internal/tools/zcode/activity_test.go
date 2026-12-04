package zcode

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
)

const t0 = int64(1791824300000) // ms

func TestActivityOf(t *testing.T) {
	now := time.UnixMilli(t0 + 60_000)
	iso := func(ms int64) string { return ISODate(time.UnixMilli(ms)) }
	cases := []struct {
		name          string
		d             Last
		a             contract.Activity
		inTurn, known bool
	}{
		{"aucun message", Last{}, contract.Activity{}, false, false},
		{"message de l'utilisateur, tour pas encore écrit",
			Last{WithMessage: true, Role: "user", Created: t0, TurnStart: t0},
			contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: iso(t0)}, true, true},
		{"assistant en cours d'écriture",
			Last{WithMessage: true, Role: "assistant", Created: t0 + 5000, TurnStart: t0},
			contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: iso(t0)}, true, true},
		{"assistant en appel d'outils",
			Last{WithMessage: true, Role: "assistant", Finish: "tool-calls", Created: t0 + 5000, Terminated: t0 + 9000, TurnStart: t0},
			contract.Activity{State: contract.ActivityWorking, Detail: "outil", Since: iso(t0)}, true, true},
		{"réponse finie, tour clos",
			Last{WithMessage: true, Role: "assistant", Finish: "stop", Created: t0, Terminated: t0 + 3000, LastTurnEnd: t0 + 3100},
			contract.Activity{State: contract.ActivityIdle, Since: iso(t0 + 3100)}, false, true},
		{"réponse finie, turn_usage pas encore écrit",
			Last{WithMessage: true, Role: "assistant", Finish: "stop", Created: t0, Terminated: t0 + 3000},
			contract.Activity{State: contract.ActivityIdle, Since: iso(t0 + 3000)}, false, true},
		{"tour annulé en appel d'outils : turn_usage le clôt",
			Last{WithMessage: true, Role: "assistant", Finish: "tool-calls", Created: t0, Terminated: t0 + 100, LastTurnEnd: t0 + 2000},
			contract.Activity{State: contract.ActivityIdle, Since: iso(t0 + 2000)}, false, true},
		{"nouveau tour après un tour clos",
			Last{WithMessage: true, Role: "user", Created: t0 + 10_000, TurnStart: t0 + 10_000, LastTurnEnd: t0},
			contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: iso(t0 + 10_000)}, true, true},
	}
	for _, c := range cases {
		a, inTurn, known := ActivityOf(c.d, now)
		if a != c.a || inTurn != c.inTurn || known != c.known {
			t.Errorf("%s : %+v %v %v, attendu %+v %v %v", c.name, a, inTurn, known, c.a, c.inTurn, c.known)
		}
	}
}

// A turn without writes for too long is no longer asserted.
func TestActivityOfFrozenTurn(t *testing.T) {
	d := Last{WithMessage: true, Role: "assistant", Created: t0, Modified: t0, TurnStart: t0}
	if _, _, known := ActivityOf(d, time.UnixMilli(t0).Add(turnFrozenAfter-time.Second)); !known {
		t.Fatal("encore frais")
	}
	if a, inTurn, known := ActivityOf(d, time.UnixMilli(t0).Add(turnFrozenAfter+time.Second)); known || inTurn {
		t.Fatalf("figé : %+v %v %v", a, inTurn, known)
	}
}
