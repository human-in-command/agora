package cursor

// the limit of a prompt according to the system, a batch of messages split into
// turns of whole messages, a too long message cut with its number and the command
// that re-reads it, a too long first prompt that takes the short welcome sheet,
// then cuts the brief with its pointer.

import (
	"agora/connector/internal/tools/turnspine"
	"fmt"
	"strings"
	"testing"
)

func TestBoundPerSystem(t *testing.T) {
	if maxPrompt("windows") != 20_000 || maxPrompt("linux") != 120_000 || maxPrompt("darwin") != 120_000 {
		t.Fatalf("bornes %d %d", maxPrompt("windows"), maxPrompt("linux"))
	}
	if promptSize("é€x", "windows") != 3 || promptSize("é€x", "linux") != 6 {
		t.Fatal("caractères sous Windows, octets ailleurs")
	}
	// A cut never falls in the middle of a character.
	if d := turnspine.StartThatHolds("aé€", 3, "linux"); d != "aé" {
		t.Fatalf("%q", d)
	}
	if d := turnspine.StartThatHolds("aé€", 2, "windows"); d != "aé" {
		t.Fatalf("%q", d)
	}
	// Beyond the limit, AgentCommand refuses: never a silent cut.
	if _, _, err := AgentCommand("linux", "/b/cursor-agent", Turn{Invite: strings.Repeat("x", 120_001), Folder: "/d"}); err == nil {
		t.Fatal("invite hors borne acceptée")
	}
	if _, _, err := AgentCommand("linux", "/b/cursor-agent", Turn{Invite: strings.Repeat("x", 120_000), Folder: "/d"}); err != nil {
		t.Fatal(err)
	}
	argv, _, _ := AgentCommand("linux", "/b/cursor-agent", Turn{Invite: strings.Repeat("x", 30_000), Folder: "/d"})
	if argv[2] != strings.Repeat("x", 30_000) {
		t.Fatal("rien n'est tronqué sous la borne")
	}
}

// messages: n messages of about `taille` characters, numbered from 101.
func messages(n, size int) []entry {
	var out []entry
	for i := range n {
		id := fmt.Sprint(101 + i)
		head := "[fil 100, msg " + id + "] emma : "
		out = append(out, entry{ID: id, Thread: "100", Text: head + strings.Repeat("m", size-len(head))})
	}
	return out
}

func TestBatchThatFits(t *testing.T) {
	l := messages(4, 7_500)
	batch, rest, note := batchThatFits(l, batchBudget("linux"), "linux")
	if len(batch) != 4 || len(rest) != 0 || note != "" {
		t.Fatalf("Linux : %d + %d (%s)", len(batch), len(rest), note)
	}
	batch, rest, note = batchThatFits(l, batchBudget("windows"), "windows")
	if len(batch) != 2 || len(rest) != 2 || batch[0].ID != "101" || batch[1].ID != "102" || rest[0].ID != "103" ||
		!strings.Contains(note, "2 message(s) deferred to next turn") {
		t.Fatalf("Windows : %d + %d (%s)", len(batch), len(rest), note)
	}
	for i, e := range batch {
		if e.Text != l[i].Text {
			t.Fatal("un message entier ne change pas")
		}
	}
	if batch, rest, _ := batchThatFits(nil, 10, "linux"); batch != nil || rest != nil {
		t.Fatal("file vide")
	}
}

func TestTooLongMessageCutWithItsNumber(t *testing.T) {
	l := append(messages(1, 150_000), messages(1, 100)...)
	batch, rest, note := batchThatFits(l, batchBudget("linux"), "linux")
	if len(batch) != 1 || len(rest) != 1 || !strings.Contains(note, "message 101") || !strings.Contains(note, "truncated") {
		t.Fatalf("%d + %d (%s)", len(batch), len(rest), note)
	}
	x := batch[0].Text
	if len(x) > batchBudget("linux") || !strings.HasPrefix(x, l[0].Text[:1000]) {
		t.Fatalf("coupé dans la place : %d", len(x))
	}
	guard := len([]rune(x[:strings.LastIndex(x, "\n[…")]))
	want := fmt.Sprintf("\n[… msg 101 truncated at %d of 150000 chars: `odea read 100 --since 100 -n 1`]", guard)
	if !strings.HasSuffix(x, want) {
		t.Fatalf("la marque : %q", x[len(x)-120:])
	}
	if strings.Contains(x, "tronqué par le connecteur") {
		t.Fatal("jamais la marque sans n°")
	}
	// Without a known Thread: the generic command, the number always.
	e := turnspine.CutMessage(entry{ID: "7", Text: strings.Repeat("é", 300)}, 200, "linux")
	if len(e.Text) > 200 || !strings.Contains(e.Text, "[… msg 7 truncated at ") || !strings.Contains(e.Text, "odea read <thread>") {
		t.Fatalf("%q", e.Text)
	}
}

func TestFirstPromptWithoutRoom(t *testing.T) {
	// The short welcome sheet itself overflows: one line in its place, the brief fits.
	x, n := firstPrompt("ident\n"+strings.Repeat("f", 130_000), func() string { return strings.Repeat("c", 125_000) },
		"Brief court.", resendBrief(100, 0), "linux")
	if len(x) > 120_000 || !strings.HasPrefix(x, "ident\nOdea — welcome sheet too long") || !strings.Contains(x, "Brief court.") ||
		!strings.Contains(n, "one-line fallback instead of sheet") {
		t.Fatalf("%d : %q / %s", len(x), x[:80], n)
	}
	// Within the limit: nothing changes, nothing in the log.
	if x, n := firstPrompt("ident\nfiche", nil, "brief", "", "linux"); x != "ident\nfiche\n\nbrief" || n != "" {
		t.Fatalf("%q %q", x, n)
	}
}

// busy: a resume turn is in progress.
func busy(q *turnspine.Queue[*conversation]) bool { return q.InProgress() }
