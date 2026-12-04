package local

import (
	"errors"
	"strings"
	"testing"
)

// The undeclared_session refusal names AGORA_REPO=aucun and a remedy an
// agent can apply on its own (not "resume the conversation").
func TestUndeclaredRefusalReachableRemedy(t *testing.T) {
	_, err := Pick([]int{4242, 3000}, map[int][2]string{3000: {"claude-code", "cle-off"}},
		testSessions(), testTools, nil, "")
	var rl *LocalRefusal
	if !errors.As(err, &rl) || rl.Code != "undeclared_session" {
		t.Fatalf("%v", err)
	}
	l := rl.Line()
	for _, expected := range []string{"AGORA_REPO=aucun", `$CLAUDE_CODE_SESSION_ID`, "agora shim claude-code demarrer",
		"agora on", "~/.agora/journal/agora.log", "hook ignored"} {
		if !strings.Contains(l, expected) {
			t.Errorf("%q manque : %s", expected, l)
		}
	}
	if strings.Contains(l, "resume the conversation") {
		t.Errorf("remède hors de portée d'un agent : %s", l)
	}
	// A tool without an identification variable: the key to give is named.
	_, err = Pick([]int{4242, 3000}, map[int][2]string{3000: {"cursor", "c"}}, testSessions(), testTools, nil, "")
	if !errors.As(err, &rl) || !strings.Contains(rl.Line(), "agora shim cursor demarrer") ||
		!strings.Contains(rl.Line(), "<session key>") {
		t.Errorf("%v", err)
	}
}
