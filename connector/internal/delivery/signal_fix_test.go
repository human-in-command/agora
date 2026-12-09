package delivery

// A tool that corrects a hook shim signal (contract.SignalFix) does so
// before the declaration — Claude Code replaces there the AGORA_ROLE
// inherited from the daemon with the role of the spawn.

import (
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type fakeFixingTool struct {
	*fakeTool
	role string
}

func (o *fakeFixingTool) FixSignal(sig contract.Signal) contract.Signal {
	sig.Role = o.role
	return sig
}

func declaredRole(t *testing.T, j *[][]any) string {
	t.Helper()
	if len(*j) != 1 {
		t.Fatalf("%d déclarations", len(*j))
	}
	return pyjson.Str(pyjson.Or(pyjson.Obj((*j)[0][2]).Get("role"), ""))
}

func TestDeclarationFixedRole(t *testing.T) {
	a, j := trialWelcome(t, &fakeFixingTool{fakeTool: &fakeTool{name: "claude-code"}, role: "Lien — retrait"})
	a.Start(startSignal(), 999, true)
	if r := declaredRole(t, j); r != "Lien — retrait" {
		t.Errorf("rôle déclaré : %q", r)
	}
	// Corrected to empty: no declared role (the signal's one, "pilote", is
	// dropped).
	a, j = trialWelcome(t, &fakeFixingTool{fakeTool: &fakeTool{name: "claude-code"}})
	a.Start(startSignal(), 999, true)
	if r := declaredRole(t, j); r != "" {
		t.Errorf("rôle déclaré : %q", r)
	}
	// Proof by the negative: a tool without correction declares the signal's
	// role.
	a, j = trialWelcome(t, &fakeTool{name: "claude-code"})
	a.Start(startSignal(), 999, true)
	if r := declaredRole(t, j); r != "pilote" {
		t.Errorf("rôle déclaré : %q", r)
	}
}
