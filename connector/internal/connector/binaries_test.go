package connector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// A dummy home directory — Claude installed by nvm (a beta test case),
// outside the service's PATH.

func testTools() []ExecutableTool {
	return []ExecutableTool{{Tool: "claude-code", Executable: "claude"}}
}

func TestRepairBinaryNotFound(t *testing.T) {
	h := t.TempDir()
	conf := pyjson.O("outils", pyjson.O("claude-code", pyjson.O("binaire", "/nulle/part/claude")))
	lines, change := RepairBinaries(conf, testTools(), h, func(string) string { return "" })
	if change || len(lines) != 1 || !strings.Contains(lines[0], "not found") {
		t.Fatalf("%v %v", lines, change)
	}
}

// At each startup, "binaire configuré …\claude.exe disparu, retrouvé dans le
// PATH en …\claude.exe", the same path. On Windows, os.Stat sets no
// execution bit: a regular file is enough; and two spellings of a same path
// (case, separators) are the same path.
func TestExecutableBySystem(t *testing.T) {
	if !executableFor(0o666, "windows") || !executableFor(0o444, "windows") {
		t.Error("Windows : un fichier régulier est exécutable")
	}
	if executableFor(0o644, "linux") || executableFor(0o644, "darwin") || !executableFor(0o755, "linux") {
		t.Error("Unix : bit d'exécution exigé")
	}
	if executableFor(os.ModeDir|0o777, "windows") || executableFor(os.ModeDir|0o755, "linux") {
		t.Error("un dossier n'est jamais exécutable")
	}
}

func TestSamePath(t *testing.T) {
	for _, c := range []struct {
		a, b, goos string
		same       bool
	}{
		{`C:\Users\clara\.local\bin\claude.exe`, `c:\users\CLARA\.local\bin\Claude.EXE`, "windows", true},
		{`C:\Users\clara\.local\bin\claude.exe`, `C:/Users/clara/.local/bin/claude.exe`, "windows", true},
		{`C:\Users\clara\.local\bin\claude.exe`, `C:\Users\clara\.local\bin\.\claude.exe`, "windows", true},
		{`C:\Users\clara\.local\bin\claude.exe`, `C:\Users\clara\AppData\claude.exe`, "windows", false},
		{"/home/x/bin/claude", "/home/x/bin//claude", "linux", true},
		{"/home/x/bin/claude", "/home/x/bin/./claude", "linux", true},
		{"/home/x/bin/claude", "/home/x/bin/Claude", "linux", false},
		{"", "", "linux", false},
	} {
		if m := samePath(c.a, c.b, c.goos); m != c.same {
			t.Errorf("memeChemin(%q, %q, %s) = %v", c.a, c.b, c.goos, m)
		}
	}
}

func TestRepairWindowsBinaryNoFalseMissing(t *testing.T) {
	// The configured binary exists, without an execution bit (what Windows
	// returns): nothing to say, nothing to rewrite.
	h := t.TempDir()
	p := filepath.Join(h, ".local", "bin", "claude.exe")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	conf := pyjson.O("outils", pyjson.O("claude-code", pyjson.O("binaire", p)))
	if l, c := reparerBinaires(conf, testTools(), h, func(string) string { return p }, "windows"); c || len(l) != 0 {
		t.Fatalf("existant : %v %v", l, c)
	}
	// The PATH returns the same path, spelled differently: not "disparu".
	missing := filepath.Join(h, "Programs", "claude.exe")
	conf = pyjson.O("outils", pyjson.O("claude-code", pyjson.O("binaire", missing)))
	other := strings.ToUpper(missing)
	if l, c := reparerBinaires(conf, testTools(), t.TempDir(), func(string) string { return other }, "windows"); c || len(l) != 0 {
		t.Fatalf("même chemin par le PATH : %v %v", l, c)
	}
	// Another path through the PATH: rewritten, as before.
	if l, c := reparerBinaires(conf, testTools(), t.TempDir(), func(string) string { return p }, "windows"); !c || len(l) != 1 ||
		!strings.Contains(l[0], "found in PATH at "+p) {
		t.Fatalf("autre chemin : %v %v", l, c)
	}
}
