package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotate(t *testing.T) {
	d := t.TempDir()
	j := filepath.Join(d, "agora.log")
	// Small: nothing moves.
	os.WriteFile(j, []byte("court\n"), 0o600)
	if err := Rotate(j); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j + ".1"); err == nil {
		t.Fatal("tourné alors qu'il est petit")
	}
	// Six rotations: never more than Files files, the most recent in .1.
	for n := 0; n < 6; n++ {
		os.WriteFile(j, []byte(fmt.Sprintf("%d\n%s", n, strings.Repeat("x", MaxSize))), 0o600)
		f, err := Open(j)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	entries, _ := os.ReadDir(d)
	if len(entries) != Files {
		t.Fatalf("%d fichiers, attendu %d", len(entries), Files)
	}
	b, _ := os.ReadFile(j + ".1")
	if !strings.HasPrefix(string(b), "5\n") {
		t.Fatalf(".1 n'est pas le plus récent : %q", string(b[:2]))
	}
	b, _ = os.ReadFile(j + ".4")
	if !strings.HasPrefix(string(b), "2\n") {
		t.Fatalf(".4 n'est pas le plus ancien gardé : %q", string(b[:2]))
	}
	if st, _ := os.Stat(j); st.Size() != 0 {
		t.Fatal("le journal courant n'est pas neuf")
	}
}

// A line added by a process other than the service (the hook shim),
// timestamped, overwriting nothing.
func TestAppend(t *testing.T) {
	j := filepath.Join(t.TempDir(), "journal", "agora.log")
	if err := Append(j, "agora cale claude demarrer", "hook ignoré : essai"); err != nil {
		t.Fatal(err)
	}
	if err := Append(j, "agora cale claude demarrer", "hook ignoré : deux"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(j)
	if err != nil {
		t.Fatal(err)
	}
	l := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(l) != 2 || !strings.HasSuffix(l[0], " agora cale claude demarrer: hook ignoré : essai") ||
		!strings.HasSuffix(l[1], "hook ignoré : deux") || len(l[0]) < 20 || l[0][4] != '-' {
		t.Fatalf("lignes : %q", l)
	}
	// One line at a time: no line break that would make two entries.
	if err := Append(j, "x", "a\nb"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(j)
	if n := strings.Count(string(b), "\n"); n != 3 {
		t.Errorf("%d lignes : %q", n, b)
	}
	if st, _ := os.Stat(j); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}
