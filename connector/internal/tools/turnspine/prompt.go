package turnspine

// Prompt sizing within the system argument limit (MaxPrompt), ensuring no
// content is ever silently truncated without a pointer to read the rest.
// Shared by the turn-based adapters (vibe, pi, dsh): the first prompt of a
// spawn (FirstPrompt) and the batching of the queued messages
// (BatchThatFits), over the queue's Entry.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxPrompt: the prompt size limit per OS (bytes, or runes on Windows).
func MaxPrompt(goos string) int {
	if goos == "windows" {
		return 20_000
	}
	return 120_000
}

// PromptSize: the size of text in the prompt unit of goos.
func PromptSize(text, goos string) int {
	if goos == "windows" {
		return utf8.RuneCountInString(text)
	}
	return len(text)
}

// PromptUnit: the name of the prompt unit of goos.
func PromptUnit(goos string) string {
	if goos == "windows" {
		return "car."
	}
	return "bytes"
}

// CleanPrompt: non-empty, NUL-free, never starting with `-` (never parsed as
// an option).
func CleanPrompt(text string) string {
	t := strings.ReplaceAll(text, "\x00", "")
	if strings.TrimSpace(t) == "" {
		t = "Session opened from Odea."
	}
	if strings.HasPrefix(strings.TrimSpace(t), "-") {
		t = "Instruction: " + t
	}
	return t
}

// ResendBrief: the pointer left when a brief is truncated.
func ResendBrief(thread, briefMsg int64) string {
	switch {
	case thread > 0 && briefMsg > 0:
		return fmt.Sprintf("[… brief truncated: rest in msg %d of thread %d]", briefMsg, thread)
	case thread > 0:
		return fmt.Sprintf("[… brief truncated: odea read %d]", thread)
	}
	return "[… brief truncated: odea threads, then odea read <thread>]"
}

// JoinPrompt: the welcome sheet above the instruction, when there is one.
func JoinPrompt(welcome, instruction string) string {
	if welcome == "" {
		return instruction
	}
	return welcome + "\n\n" + instruction
}

// FirstPrompt (pure): fits welcome + instruction within the OS prompt limit.
func FirstPrompt(welcome string, short func() string, instruction, resend, goos string) (string, string) {
	max := MaxPrompt(goos)
	prompt := JoinPrompt(welcome, instruction)
	n := PromptSize(prompt, goos)
	if n <= max {
		return prompt, ""
	}
	note := fmt.Sprintf("first prompt of %d %s > limit %d", n, PromptUnit(goos), max)
	ident, _, _ := strings.Cut(welcome, "\n")
	if welcome != "" && short != nil {
		if c := short(); c != "" {
			welcome = JoinWelcome(ident, c)
			note += ": short sheet"
			if prompt = JoinPrompt(welcome, instruction); PromptSize(prompt, goos) <= max {
				return prompt, note
			}
		}
	}
	end := "\n" + resend
	room := func() int {
		return max - PromptSize(JoinPrompt(welcome, ""), goos) - PromptSize(end, goos)
	}
	if welcome != "" && room() < max/4 {
		welcome = JoinWelcome(ident, "Odea — welcome sheet too long for the first prompt: run `odea welcome` to read it")
		note += ": one-line fallback instead of sheet"
		if prompt = JoinPrompt(welcome, instruction); PromptSize(prompt, goos) <= max {
			return prompt, note
		}
	}
	start := StartThatHolds(instruction, room(), goos)
	note += fmt.Sprintf(": brief truncated to %d of %d chars (%s)", len([]rune(start)), len([]rune(instruction)), resend)
	return JoinPrompt(welcome, start+end), note
}

// JoinWelcome: the identity line above the sheet.
func JoinWelcome(ident, sheet string) string {
	if ident == "" {
		return sheet
	}
	return ident + "\n" + sheet
}

// BatchHeader: the line a turn's prompt starts with.
func BatchHeader(name string) string {
	return fmt.Sprintf("Odea — message(s) for this conversation; your odea commands "+
		"already target it (ODEA_SESSION_ID), otherwise: odea -s %s <command>.", name)
}

// BatchBudget: the room left for the messages once the header is counted.
func BatchBudget(goos string) int {
	return MaxPrompt(goos) - PromptSize(BatchHeader(strings.Repeat("0", 20))+"\n\n", goos)
}

// BatchThatFits (pure): prefix of `file` that fits within `budget`, plus the rest.
func BatchThatFits(file []Entry, budget int, goos string) (batch, rest []Entry, note string) {
	if len(file) == 0 {
		return nil, nil, ""
	}
	if PromptSize(file[0].Text, goos) > budget {
		e := CutMessage(file[0], budget, goos)
		note = fmt.Sprintf("message %s of %d %s > budget %d: truncated", OrNotice(e.ID),
			PromptSize(file[0].Text, goos), PromptUnit(goos), budget)
		batch, rest = []Entry{e}, file[1:]
	} else {
		total, n := 0, 0
		for n < len(file) {
			t := PromptSize(file[n].Text, goos)
			if n > 0 {
				t += 2
			}
			if total+t > budget {
				break
			}
			total += t
			n++
		}
		batch, rest = file[:n], file[n:]
	}
	if len(rest) > 0 {
		if note != "" {
			note += " ; "
		}
		note += fmt.Sprintf("%d message(s) deferred to next turn (limit %d %s)", len(rest), MaxPrompt(goos), PromptUnit(goos))
	}
	return append([]Entry(nil), batch...), append([]Entry(nil), rest...), note
}

// OrNotice: the label of an entry without id in a truncation note.
func OrNotice(id string) string {
	if id == "" {
		return "(avis)"
	}
	return id
}

// CutMessage: one entry cut to the budget, with a pointer to read the rest.
func CutMessage(e Entry, budget int, goos string) Entry {
	total := len([]rune(e.Text))
	mark := func(n int) string {
		read := "odea read <thread>"
		if id, err := strconv.ParseInt(e.ID, 10, 64); err == nil && id > 0 && e.Thread != "" {
			read = fmt.Sprintf("odea read %s --since %d -n 1", e.Thread, id-1)
		}
		if e.ID == "" {
			return fmt.Sprintf("\n[… notice truncated at %d of %d chars]", n, total)
		}
		return fmt.Sprintf("\n[… msg %s truncated at %d of %d chars: `%s`]", e.ID, n, total, read)
	}
	start := StartThatHolds(e.Text, budget-PromptSize(mark(total), goos), goos)
	return Entry{ID: e.ID, Thread: e.Thread, Text: start + mark(len([]rune(start)))}
}

// StartThatHolds: the longest prefix of text that fits in n prompt units.
func StartThatHolds(text string, n int, goos string) string {
	if n <= 0 {
		return ""
	}
	if PromptSize(text, goos) <= n {
		return text
	}
	if goos == "windows" {
		return string([]rune(text)[:n])
	}
	b := []byte(text)
	i := n
	if i > len(b) {
		i = len(b)
	}
	for i > 0 && !utf8.RuneStart(b[i]) {
		i--
	}
	return string(b[:i])
}
