package pi

import (
	"strings"
	"testing"
)

func TestCleanPrompt(t *testing.T) {
	t.Parallel()
	if got := cleanPrompt(""); got == "" {
		t.Fatal("empty prompt must get a placeholder")
	}
	if got := cleanPrompt("  \n "); got == "" {
		t.Fatal("blank prompt must get a placeholder")
	}
	if got := cleanPrompt("-rf /"); !strings.HasPrefix(got, "Instruction: ") {
		t.Fatalf("prompt starting with - : %q", got)
	}
	if got := cleanPrompt("a\x00b"); strings.ContainsRune(got, 0) {
		t.Fatal("NUL must be stripped")
	}
}

func TestBatchThatFits(t *testing.T) {
	t.Parallel()
	file := []entry{
		{id: "1", thread: "4941", text: "first"},
		{id: "2", thread: "4941", text: "second"},
		{id: "3", thread: "4941", text: "third"},
	}
	budget := promptSize("first", "linux") + promptSize("second", "linux") + 2 + 2
	batch, rest, note := batchThatFits(file, budget, "linux")
	if len(batch) != 2 || len(rest) != 1 || note == "" {
		t.Fatalf("batch=%d rest=%d note=%q", len(batch), len(rest), note)
	}
	// one oversized message is cut with a pointer, never dropped silently
	big := entry{id: "9", thread: "4941", text: strings.Repeat("x", 5000)}
	batch, rest, note = batchThatFits([]entry{big}, 1000, "linux")
	if len(batch) != 1 || len(rest) != 0 || !strings.Contains(batch[0].text, "truncated") {
		t.Fatalf("oversized: batch=%d rest=%d text=%q", len(batch), len(rest), batch[0].text)
	}
	if !strings.Contains(batch[0].text, "odea read 4941") {
		t.Fatalf("the cut carries the pointer: %q", batch[0].text)
	}
}

func TestFirstPromptFits(t *testing.T) {
	t.Parallel()
	welcome := "Odea — bienvenue\n" + strings.Repeat("w", 200)
	instruction := "instruction de lancement"
	p, note := firstPrompt(welcome, nil, instruction, "[…]", "linux")
	if note != "" || p != welcome+"\n\n"+instruction {
		t.Fatalf("fits as is: note=%q", note)
	}
	// over the limit: the brief is cut with the resend pointer, never silently
	big := strings.Repeat("i", maxPrompt("linux")+50)
	p, note = firstPrompt("", nil, big, "odea read 4941", "linux")
	if !strings.Contains(note, "truncated") || !strings.Contains(p, "odea read 4941") {
		t.Fatalf("truncated: note=%q tail=%q", note, p[len(p)-60:])
	}
	if promptSize(p, "linux") > maxPrompt("linux") {
		t.Fatal("the result must fit the limit")
	}
}

func TestBatchHeader(t *testing.T) {
	t.Parallel()
	h := batchHeader("abc")
	if !strings.Contains(h, "ODEA_SESSION_ID") || !strings.Contains(h, "odea -s abc") {
		t.Fatalf("header: %q", h)
	}
}
