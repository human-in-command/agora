package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPaths(t *testing.T) {
	c := For("/home/x", "linux")
	if c.Binary != filepath.Join("/home/x", ".agora", "bin", "agora") || c.Socket != filepath.Join("/home/x", ".agora", "run", "agora.sock") {
		t.Errorf("%+v", c)
	}
	if w := For("/home/x", "windows"); !strings.HasSuffix(w.Binary, "agora.exe") || !strings.HasSuffix(w.Previous, "agora.exe.precedent") {
		t.Errorf("%+v", w)
	}
	if err := c.CheckSocket("darwin"); err != nil {
		t.Error(err)
	}
	long := For("/"+strings.Repeat("d", 90), "darwin")
	if err := long.CheckSocket("darwin"); err != ErrSocketTooLong {
		t.Errorf("%d octets acceptés sous macOS", len(long.Socket))
	}
}

func TestExistingTokenFallback(t *testing.T) {
	home := t.TempDir()
	c := For(home, "linux")
	if err := os.MkdirAll(c.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
	// Neither exists -> canonical ~/.agora/token.
	if got := c.ExistingToken(); got != c.Token || filepath.Base(got) != "token" {
		t.Fatalf("neither exists: got %q, want %q", got, c.Token)
	}
	// Only legacy ~/.agora/jeton exists -> falls back transparently.
	if err := os.WriteFile(c.LegacyToken, []byte("agora2-legacy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.ExistingToken(); got != c.LegacyToken {
		t.Fatalf("legacy only: got %q, want %q", got, c.LegacyToken)
	}
	// Both exist -> canonical ~/.agora/token wins.
	if err := os.WriteFile(c.Token, []byte("agora2-new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.ExistingToken(); got != c.Token {
		t.Fatalf("both exist: got %q, want %q", got, c.Token)
	}
}
