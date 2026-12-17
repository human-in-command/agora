package cursor

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestTightenCursor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux et macOS seulement")
	}
	src, err := os.ReadFile("rights.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"os.ReadFile", "os.Open", "os.ReadDir", "io.ReadAll", "ioutil."} {
		if bytes.Contains(src, []byte(word)) {
			t.Fatalf("rights.go ouvre le contenu (%s)", word)
		}
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, cliConfigName)
	contents := []byte(`{"authInfo":"jeton-test"}`)

	if g := wantedRights(cfg, 0o664); g != 0o600 {
		t.Fatalf("fichier 0664 : %04o", g)
	}
	if g := wantedRights(cfg, 0o600); g != 0o600 {
		t.Fatalf("fichier déjà 0600 : %04o", g)
	}
	if g := wantedRights(cfg, 0o400); g != 0o400 {
		t.Fatalf("fichier 0400 ne dépasse pas 0600 : %04o", g)
	}
	if g := wantedRights(dir, os.ModeDir|0o775); g != 0o700 {
		t.Fatalf("dossier 0775 : %04o", g)
	}
	if g := wantedRights(dir, os.ModeDir|0o700); g != 0o700 {
		t.Fatalf("dossier déjà 0700 : %04o", g)
	}
	if g := wantedRights(filepath.Join(dir, "autre"), 0o666); g != 0o666 {
		t.Fatalf("autre fichier : %04o", g)
	}

	if err := os.WriteFile(cfg, contents, 0o664); err != nil {
		t.Fatal(err)
	}
	setRights(t, dir, cfg, 0o775, 0o664)
	journal := placeAgent(dir, "linux")
	journal.tightenCursor()
	if m := modeOf(t, cfg); m != 0o600 {
		t.Fatalf("fichier %04o, attendu 0600", m)
	}
	if m := modeOf(t, dir); m != 0o700 {
		t.Fatalf("dossier %04o, attendu 0700", m)
	}
	read, err := os.ReadFile(cfg)
	if err != nil || !bytes.Equal(read, contents) {
		t.Fatalf("contenu %q %v", read, err)
	}
	wantsLines(t, journal.lines, []string{
		fmt.Sprintf("cursor-agent : permissions on %s tightened (%04o → %04o)", dir, 0o775, 0o700),
		fmt.Sprintf("cursor-agent : permissions on %s tightened (%04o → %04o)", cfg, 0o664, 0o600),
	})
	for _, l := range journal.lines {
		if strings.Contains(l, "jeton-test") || strings.Contains(l, "authInfo") {
			t.Fatalf("le journal porte le contenu : %s", l)
		}
	}

	beforeFile, beforeFolder := inodeMark(t, cfg), inodeMark(t, dir)
	journal.lines = nil
	journal.tightenCursor()
	if len(journal.lines) != 0 {
		t.Fatalf("déjà 0600 et 0700, journal %q", journal.lines)
	}
	if inodeMark(t, cfg) != beforeFile || inodeMark(t, dir) != beforeFolder {
		t.Fatal("déjà 0600 ou 0700 : chmod quand même")
	}
	if m := modeOf(t, cfg); m != 0o600 {
		t.Fatalf("fichier déjà 0600 touché : %04o", m)
	}

	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	setRights(t, dir, "", 0o775, 0)
	journal.lines = nil
	journal.tightenCursor()
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("fichier absent recréé : %v", err)
	}
	if m := modeOf(t, dir); m != 0o700 {
		t.Fatalf("dossier %04o", m)
	}
	wantsLines(t, journal.lines, []string{
		fmt.Sprintf("cursor-agent : permissions on %s tightened (%04o → %04o)", dir, 0o775, 0o700),
	})

	if err := os.WriteFile(cfg, contents, 0o664); err != nil {
		t.Fatal(err)
	}
	setRights(t, dir, cfg, 0o775, 0o664)
	darwin := placeAgent(dir, "darwin")
	darwin.tightenCursor()
	if m := modeOf(t, cfg); m != 0o600 {
		t.Fatalf("darwin fichier %04o", m)
	}
	if m := modeOf(t, dir); m != 0o700 {
		t.Fatalf("darwin dossier %04o", m)
	}

	setRights(t, dir, cfg, 0o775, 0o664)
	windows := placeAgent(dir, "windows")
	windows.tightenCursor()
	if m := modeOf(t, cfg); m != 0o664 {
		t.Fatalf("windows a touché le fichier : %04o", m)
	}
	if m := modeOf(t, dir); m != 0o775 {
		t.Fatalf("windows a touché le dossier : %04o", m)
	}
	if len(windows.lines) != 0 {
		t.Fatalf("windows journal %q", windows.lines)
	}
}

type agentJournal struct {
	Agent
	lines []string
}

func placeAgent(dir, Goos string) *agentJournal {
	j := &agentJournal{}
	j.Tool = AgentTool
	j.Goos = Goos
	j.cursorFolder = dir
	j.Journal = func(s string) { j.lines = append(j.lines, s) }
	return j
}

func setRights(t *testing.T, dir, cfg string, folder, file os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, folder); err != nil {
		t.Fatal(err)
	}
	if cfg == "" {
		return
	}
	if err := os.Chmod(cfg, file); err != nil {
		t.Fatal(err)
	}
}

func inodeMark(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	v := reflect.ValueOf(info.Sys())
	if v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	for _, name := range []string{"Ctim", "Ctimespec"} {
		f := v.FieldByName(name)
		if !f.IsValid() {
			continue
		}
		sec, nsec := f.FieldByName("Sec"), f.FieldByName("Nsec")
		if sec.IsValid() && nsec.IsValid() {
			return fmt.Sprintf("%d.%d", sec.Int(), nsec.Int())
		}
	}
	t.Fatalf("ctime introuvable pour %s (%T)", path, info.Sys())
	return ""
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func wantsLines(t *testing.T, lines, expectedOnes []string) {
	t.Helper()
	if strings.Join(lines, "\n") != strings.Join(expectedOnes, "\n") {
		t.Fatalf("journal %q, attendu %q", lines, expectedOnes)
	}
}
