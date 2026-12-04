package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Only an ordinary agora-*.txt file placed directly in the temporary folder
// is throwaway.
func TestThrowawayFile(t *testing.T) {
	temp := t.TempDir()
	elsewhere := t.TempDir()
	write := func(path string) string {
		if err := os.WriteFile(path, []byte("texte"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write(filepath.Join(temp, "agora-recez.txt"))
	if !throwawayFile(good, []string{"", temp}) {
		t.Errorf("%s : jetable attendu", good)
	}
	// The temporary folder recognized by SameFile, not by its spelling.
	if !throwawayFile(good, []string{temp + string(filepath.Separator) + "."}) {
		t.Errorf("%s : dossier temporaire écrit autrement non reconnu", good)
	}
	os.Mkdir(filepath.Join(temp, "sous"), 0o700)
	subFolder := write(filepath.Join(temp, "sous", "agora-recez.txt"))
	otherName := write(filepath.Join(temp, "rapport.txt"))
	otherExt := write(filepath.Join(temp, "agora-recez.md"))
	outsideTemp := write(filepath.Join(elsewhere, "agora-recez.txt"))
	folder := filepath.Join(temp, "agora-dossier.txt")
	os.Mkdir(folder, 0o700)
	link := filepath.Join(temp, "agora-lien.txt")
	if err := os.Symlink(outsideTemp, link); err != nil {
		t.Fatal(err)
	}
	for _, refused := range []string{subFolder, otherName, otherExt, outsideTemp, folder, link,
		filepath.Join(temp, "agora-absent.txt")} {
		if throwawayFile(refused, []string{temp}) {
			t.Errorf("%s : jetable, attendu non", refused)
		}
	}
	if throwawayFile(good, []string{"", filepath.Join(temp, "absent")}) {
		t.Errorf("sans dossier temporaire existant : jetable, attendu non")
	}
}

// deleteThrowaway: the temporary folder through $TEMP or TMPDIR
// (os.TempDir).
func TestDeleteThrowaway(t *testing.T) {
	temp, elsewhere := t.TempDir(), t.TempDir()
	t.Setenv("TEMP", temp)
	t.Setenv("TMPDIR", elsewhere)
	good := filepath.Join(temp, "agora-recez.txt")
	guard := filepath.Join(temp, "notes.txt")
	for _, p := range []string{good, guard} {
		os.WriteFile(p, []byte("x"), 0o600)
	}
	deleteThrowaway(good)
	deleteThrowaway(guard)
	deleteThrowaway("")
	if _, err := os.Stat(good); !os.IsNotExist(err) {
		t.Errorf("%s : toujours là", good)
	}
	if _, err := os.Stat(guard); err != nil {
		t.Errorf("%s : supprimé", guard)
	}
	viaTmpdir := filepath.Join(elsewhere, "agora-recez.txt")
	os.WriteFile(viaTmpdir, []byte("x"), 0o600)
	deleteThrowaway(viaTmpdir)
	if _, err := os.Stat(viaTmpdir); !os.IsNotExist(err) {
		t.Errorf("%s (TMPDIR) : toujours là", viaTmpdir)
	}
}
