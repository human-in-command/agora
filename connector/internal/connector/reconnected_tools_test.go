package connector

import (
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

func TestReconnectedToolsOnlyOnTheWayBack(t *testing.T) {
	view := []any{
		pyjson.O("tool", "alpha", "state", contract.Connected),
		pyjson.O("tool", "beta", "state", contract.Connected),
		pyjson.O("tool", "gamma", "state", contract.Disconnected),
		pyjson.O("tool", "delta", "state", contract.Connected),
	}
	before := map[string]string{
		"alpha": contract.Disconnected, // back: refresh
		"beta":  contract.Connected,    // nothing changed
		"gamma": contract.Connected,    // cut, not back
		// delta: first reading, not a way back
	}
	got := reconnectedTools(before, view)
	if len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("reconnectedTools = %v, want [alpha]", got)
	}
	if st := connectionStates(view); st["gamma"] != contract.Disconnected || len(st) != 4 {
		t.Fatalf("connectionStates = %v", st)
	}
}
