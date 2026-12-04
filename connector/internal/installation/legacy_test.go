package installation

import (
	"os"
	"path/filepath"
	"testing"
)

// Everything happens in a dummy home directory (t.TempDir) — never the real
// ~/.claude, ~/.config/agora or ~/.agora.

func write(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNothingWhenClean(t *testing.T) {
	h := t.TempDir()
	env := &LegacyEnv{Home: h}
	a := DetectLegacyInstall(env)
	if len(a.Items) != 0 || len(a.Notes) != 0 {
		t.Fatalf("poste propre : %+v", a)
	}
}
