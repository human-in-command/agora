package connector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/zcode"
)

// The Windows machine's case with the real ZCode: ~/.zcode/cli/config.json
// does not exist — startup creates it with the three hooks; a foreign hook
// of an existing file is kept, and a backup precedes the write.
func TestRepairHooksZCodeCreatesAndCompletesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	z := zcode.New(machine.LocalePath(), nil, nil)
	c := &Connector{Tools: []contract.Tool{z}, states: map[string]string{"zcode": "detecte"},
		installations: map[string]*contract.Installation{"zcode": {Binary: "/x/zcode"}}}
	file := filepath.Join(home, ".zcode", "cli", "config.json")

	if l := c.RepairHooks(); len(l) != 1 || !strings.Contains(l[0], "missing") {
		t.Fatalf("journal : %q", l)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"SessionStart", "UserPromptSubmit", "Stop", "cale zcode demarrer"} {
		if !strings.Contains(string(b), e) {
			t.Fatalf("%s absent de %s", e, b)
		}
	}
	if l := c.RepairHooks(); len(l) != 0 {
		t.Fatalf("second passage : %q", l)
	}

	// A file with another hook and without ours: completed, the rest kept.
	other := `{"model":"glm","hooks":{"enabled":true,"events":{"Stop":[{"hooks":[{"type":"command","command":"autre-hook","enabled":true}]}]}}}`
	if err := os.WriteFile(file, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	l := c.RepairHooks()
	if len(l) != 1 || !strings.Contains(l[0], "sauvegarde") {
		t.Fatalf("journal : %q", l)
	}
	b, _ = os.ReadFile(file)
	if !strings.Contains(string(b), "autre-hook") || !strings.Contains(string(b), `"model": "glm"`) || !strings.Contains(string(b), "cale zcode invite") {
		t.Fatalf("fichier : %s", b)
	}
}
