package cursor

import (
	"agora/connector/internal/tools/turnspine"
	"strings"
	"testing"
)

// the error output of cursor-agent comes back up, bounded, in the failure of a
// spawn or a resume, and in the log.

// trustStderr: the form of the refusal seen on a Windows machine, colors
// and frame included.
const trustStderr = "\x1b[33m╭──────────────────────────────╮\x1b[0m\n" +
	"│ \x1b[1mWorkspace Trust Required\x1b[0m │\n" +
	"│                              │\n" +
	"│ Cursor needs your permission to work in C:\\Sources\\ws. │\n" +
	"│ Pass --trust, --yolo, or -f to trust this workspace. │\n" +
	"╰──────────────────────────────╯\n"

func TestEndErrors(t *testing.T) {
	got := turnspine.EndErrors(trustStderr)
	if got != "Workspace Trust Required … Pass --trust, --yolo, or -f to trust this workspace." {
		t.Fatalf("%q", got)
	}
	for entry, expected := range map[string]string{
		"":                       "",
		"  \n\r\n ─── \n":        "",
		"Error: boom\n":          "Error: boom",
		"un\r\ndeux\r\n":         "un … deux",
		"\x1b]0;titre\x07seul\n": "seul",
	} {
		if g := turnspine.EndErrors(entry); g != expected {
			t.Errorf("%q : %q, attendu %q", entry, g, expected)
		}
	}
	long := strings.Repeat("é", 1000) + "\n" + strings.Repeat("x", 1000)
	if g := turnspine.EndErrors(long); len([]rune(g)) > 2*160+10 {
		t.Fatalf("bornée : %d caractères", len([]rune(g)))
	}
}
