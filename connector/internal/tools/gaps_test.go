package tools

import (
	"testing"
	"unicode/utf8"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// all: the adapters, in a throwaway home directory (their state is never the
// machine's own).
func all(t *testing.T) []contract.Tool {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	return All(machine.LocalePath(), pyjson.New(), nil)
}

// Each adapter that spawns declares what its tool says differently from Agora;
// the texts fit within the server's limits (10 discrepancies, 300 characters per
// field) and `When` is known.
func TestGapsOfLaunchingAdapters(t *testing.T) {
	launchingOnes := 0
	for _, o := range all(t) {
		e, declare := o.(contract.ToolGaps)
		if _, launched := o.(contract.Launches); launched {
			launchingOnes++
			if !declare || len(e.Gaps()) == 0 {
				t.Errorf("%s lance sans déclarer ses écarts", o.Name())
				continue
			}
			hasLaunched := false
			for _, x := range e.Gaps() {
				if x.When == contract.GapLaunched {
					hasLaunched = true
				}
			}
			if !hasLaunched {
				t.Errorf("%s launches without declaring a GapLaunched gap", o.Name())
			}
		}
		if !declare {
			continue
		}
		if n := len(e.Gaps()); n > 10 {
			t.Errorf("%s : %d écarts (10 au plus)", o.Name(), n)
		}
		for _, x := range e.Gaps() {
			if x.When != contract.GapAlways && x.When != contract.GapLaunched {
				t.Errorf("%s : quand %q", o.Name(), x.When)
			}
			for _, s := range []string{x.Instruction, x.Reading} {
				if s == "" || utf8.RuneCountInString(s) > 300 {
					t.Errorf("%s : champ vide ou trop long : %q", o.Name(), s)
				}
			}
		}
	}
	if launchingOnes < 3 {
		t.Fatalf("%d adaptateurs qui lancent (Claude Code, ZCode, cursor-agent attendus)", launchingOnes)
	}
}

// Cursor's IDE declares none: a human is in front of it, and AskQuestion reaches
// them.
func TestCursorIDEWithoutGap(t *testing.T) {
	for _, o := range all(t) {
		if _, declare := o.(contract.ToolGaps); declare && o.Name() == "cursor-ide" {
			t.Fatal("cursor-ide déclare des écarts")
		}
	}
}
