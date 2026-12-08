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

func TestLegacyDirFallback(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".agora")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}

	// Fresh install -> canonical English directory names.
	fresh := For(home, "linux")
	if fresh.State != filepath.Join(base, "state") ||
		fresh.Deliveries != filepath.Join(base, "state", "livraisons.json") ||
		fresh.Update != filepath.Join(base, "state", "maj.json") ||
		fresh.Lock != filepath.Join(base, "state", "connecteur.lock") ||
		fresh.Journal != filepath.Join(base, "logs", "agora.log") ||
		fresh.Backups != filepath.Join(base, "backups") {
		t.Fatalf("fresh paths = %+v", fresh)
	}

	// Existing host with legacy French directories -> transparent fallback.
	for _, legacy := range []string{"etat", "journal", "sauvegardes"} {
		if err := os.MkdirAll(filepath.Join(base, legacy), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	migrated := For(home, "linux")
	if migrated.State != filepath.Join(base, "etat") ||
		migrated.Deliveries != filepath.Join(base, "etat", "livraisons.json") ||
		migrated.Update != filepath.Join(base, "etat", "maj.json") ||
		migrated.Lock != filepath.Join(base, "etat", "connecteur.lock") ||
		migrated.Journal != filepath.Join(base, "journal", "agora.log") ||
		migrated.Backups != filepath.Join(base, "sauvegardes") {
		t.Fatalf("legacy fallback paths = %+v", migrated)
	}

	// Once canonical directories exist, they take precedence over legacy ones.
	for _, canonical := range []string{"state", "logs", "backups"} {
		if err := os.MkdirAll(filepath.Join(base, canonical), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	both := For(home, "linux")
	if both.State != filepath.Join(base, "state") ||
		both.Journal != filepath.Join(base, "logs", "agora.log") ||
		both.Backups != filepath.Join(base, "backups") {
		t.Fatalf("canonical precedence paths = %+v", both)
	}
}
