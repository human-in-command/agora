package installation

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// forbiddenReader: fails the test if it is read — standard input outside a
// terminal is never read for ticking.
type forbiddenReader struct{ t *testing.T }

func (l forbiddenReader) Read([]byte) (int, error) {
	l.t.Helper()
	l.t.Error("l'entrée hors terminal a été lue")
	return 0, io.EOF
}

func TestIsTerminalRefusesOrdinaryReader(t *testing.T) {
	if isTerminal(strings.NewReader("3\n")) {
		t.Fatal("un lecteur de texte n'est pas un terminal")
	}
	if isTerminal(nil) {
		t.Fatal("nil n'est pas un terminal")
	}
}

func TestIsTerminalRefusesPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Skip(err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(r) {
		t.Fatal("un tube n'est pas un terminal")
	}
}

func TestIsTerminalRefusesEmpty(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("le périphérique nul n'est pas un terminal")
	}
}

func TestKeyboardRefusesReaderWithoutReading(t *testing.T) {
	if k, ok := keyboard(forbiddenReader{t}); ok || k != nil {
		t.Fatalf("pas de clavier attendu : %v %v", k, ok)
	}
}

// Git Bash on Windows: standard input is a pipe, but a console exists. The
// keyboard only looks at standard input: pipe = refusal, without ever
// looking for a console.
func TestPipedKeyboardRefusedEvenWithConsole(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Skip(err)
	}
	defer r.Close()
	defer w.Close()
	w.WriteString("3\n")
	if k, ok := keyboard(r); ok || k != nil {
		t.Fatal("un tube n'est pas un clavier, console ou non")
	}
}

func TestKeyboardRefusesEmpty(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if k, ok := keyboard(f); ok || k != nil {
		t.Fatal("le périphérique nul n'est pas un clavier")
	}
}

func TestOutsideTerminalRefusal(t *testing.T) {
	var output bytes.Buffer
	in := &installation{o: Options{Output: &output, Text: true, Review: true}}
	d := testDetection()
	tail := 0
	code := in.refuseOutsideTerminal(d, DefaultDecisions(d), func() { tail++ })
	s := output.String()
	if code == OK || code != Refusal {
		t.Fatalf("code de sortie %d, attendu Refus", code)
	}
	if tail != 1 {
		t.Fatalf("les étapes non destructives doivent rester affichées (%d)", tail)
	}
	if !strings.Contains(s, "1 [x]") {
		t.Fatalf("la liste doit être affichée :\n%s", s)
	}
	for _, m := range []string{"cleanup must be confirmed by a human", "agora install --review", "in a terminal", "open the page", "nothing was changed"} {
		if !strings.Contains(s, m) {
			t.Fatalf("le refus doit dire %q :\n%s", m, s)
		}
	}
	if strings.Contains(s, "Numbers to toggle") {
		t.Fatal("aucune invite de saisie hors terminal")
	}
}
