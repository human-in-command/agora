package delivery

// The path of the welcome sheet exists in only one place (WelcomeSheetPath);
// ZCode, which does not import this package, receives it through
// contract.WelcomeContext.

import (
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

var _ contract.WelcomeContext = (*Welcome)(nil)

func TestWelcomeSheetPathFromContext(t *testing.T) {
	var a contract.WelcomeContext = &Welcome{}
	if c := a.WelcomeSheetPath(80, "startup"); c != WelcomeSheetPath(80, "startup") ||
		!strings.Contains(c, "access=command") || strings.Contains(c, "short=true") {
		t.Errorf("démarrage : %q", c)
	}
	if c := a.WelcomeSheetPath(80, "resume"); !strings.Contains(c, "access=command&short=true") {
		t.Errorf("reprise : %q", c)
	}
}
