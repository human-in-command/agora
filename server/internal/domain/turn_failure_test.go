package domain

import (
	"strings"
	"testing"
)

func TestTurnFailureCause(t *testing.T) {
	if got := TurnFailureCause("  Authentication\nrequired. "); got != "Authentication required" {
		t.Fatalf("got %q", got)
	}
	if got := TurnFailureCause(" \n"); got != "unknown error" {
		t.Fatalf("got %q", got)
	}
	if n := len([]rune(TurnFailureCause(strings.Repeat("é", 500)))); n != turnFailureCauseMax {
		t.Fatalf("%d characters", n)
	}
}

func TestTurnFailureLine(t *testing.T) {
	if got := TurnFailureLine("Authentication required", "cursor-agent", "workstation", true); got !=
		"Authentication required. Sign in to cursor-agent on workstation again." {
		t.Fatalf("got %q", got)
	}
	if got := TurnFailureLine("exit status 1", "codex", "workstation", false); got != "exit status 1." {
		t.Fatalf("got %q", got)
	}
}
