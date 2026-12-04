package connector

import (
	"errors"
	"testing"

	"agora/connector/internal/api"
)

// Loop's count of timeouts in a row.
func TestConsecutiveTimeouts(t *testing.T) {
	if errors.Is(&api.Unreachable{Reason: "TimeoutError : timed out"}, api.ErrTimeout) {
		t.Fatal("un Injoignable sans cause ne doit pas passer pour un délai")
	}
	n := 0
	for _, err := range []error{errTestTimeout{}, errTestTimeout{}, &api.Refusal{Code: 500}, errTestTimeout{},
		nil, errTestTimeout{}, errTestTimeout{}, errTestTimeout{}} {
		n = consecutiveTimeouts(n, err)
	}
	if n != TimeoutsBeforeClose {
		t.Fatalf("compte : %d, attendu %d (remis à zéro par le refus et le succès)", n, TimeoutsBeforeClose)
	}
}

type errTestTimeout struct{}

func (errTestTimeout) Error() string        { return "délai" }
func (errTestTimeout) Is(target error) bool { return target == api.ErrTimeout }
