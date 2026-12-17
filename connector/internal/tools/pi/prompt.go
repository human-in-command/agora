package pi

// Prompt sizing within the system argument limit (maxPrompt), ensuring no
// content is ever silently truncated without a pointer to read the rest.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// shortSheet: the short welcome sheet of the session, "" if unreachable.
func (a *Agent) shortSheet(sid int64) string {
	a.mu.Lock()
	read := a.sheet
	a.mu.Unlock()
	if read == nil || sid <= 0 {
		return ""
	}
	t, err := read(sid, true)
	if err != nil {
		a.journal("session %d: short sheet unreachable (%v)", sid, err)
		return ""
	}
	return strings.TrimSpace(t)
}

func resendBrief(thread, briefMsg int64) string {
	switch {
	case thread > 0 && briefMsg > 0:
		return fmt.Sprintf("[… brief truncated: rest in msg %d of thread %d]", briefMsg, thread)
	case thread > 0:
		return fmt.Sprintf("[… brief truncated: odea read %d]", thread)
	}
	return "[… brief truncated: odea threads, then odea read <thread>]"
}

func joinPrompt(welcome, instruction string) string {
	if welcome == "" {
		return instruction
	}
	return welcome + "\n\n" + instruction
}

// firstPrompt (pure): fits welcome + instruction within the OS prompt limit.
func firstPrompt(welcome string, short func() string, instruction, resend, goos string) (string, string) {
	max := maxPrompt(goos)
	prompt := joinPrompt(welcome, instruction)
	n := promptSize(prompt, goos)
	if n <= max {
		return prompt, ""
	}
	note := fmt.Sprintf("first prompt of %d %s > limit %d", n, promptUnit(goos), max)
	ident, _, _ := strings.Cut(welcome, "\n")
	if welcome != "" && short != nil {
		if c := short(); c != "" {
			welcome = joinWelcome(ident, c)
			note += ": short sheet"
			if prompt = joinPrompt(welcome, instruction); promptSize(prompt, goos) <= max {
				return prompt, note
			}
		}
	}
	end := "\n" + resend
	room := func() int {
		return max - promptSize(joinPrompt(welcome, ""), goos) - promptSize(end, goos)
	}
	if welcome != "" && room() < max/4 {
		welcome = joinWelcome(ident, "Odea — welcome sheet too long for the first prompt: run `odea welcome` to read it")
		note += ": one-line fallback instead of sheet"
		if prompt = joinPrompt(welcome, instruction); promptSize(prompt, goos) <= max {
			return prompt, note
		}
	}
	start := startThatHolds(instruction, room(), goos)
	note += fmt.Sprintf(": brief truncated to %d of %d chars (%s)", len([]rune(start)), len([]rune(instruction)), resend)
	return joinPrompt(welcome, start+end), note
}

func joinWelcome(ident, sheet string) string {
	if ident == "" {
		return sheet
	}
	return ident + "\n" + sheet
}

func startThatHolds(text string, n int, goos string) string {
	if n <= 0 {
		return ""
	}
	if promptSize(text, goos) <= n {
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

func batchHeader(name string) string {
	return fmt.Sprintf("Odea — message(s) for this conversation; your odea commands "+
		"already target it (ODEA_SESSION_ID), otherwise: odea -s %s <command>.", name)
}

func batchBudget(goos string) int {
	return maxPrompt(goos) - promptSize(batchHeader(strings.Repeat("0", 20))+"\n\n", goos)
}

// batchThatFits (pure): prefix of `file` that fits within `budget`, plus the rest.
func batchThatFits(file []entry, budget int, goos string) (batch, rest []entry, note string) {
	if len(file) == 0 {
		return nil, nil, ""
	}
	if promptSize(file[0].text, goos) > budget {
		e := cutMessage(file[0], budget, goos)
		note = fmt.Sprintf("message %s of %d %s > budget %d: truncated", orNotice(e.id),
			promptSize(file[0].text, goos), promptUnit(goos), budget)
		batch, rest = []entry{e}, file[1:]
	} else {
		total, n := 0, 0
		for n < len(file) {
			t := promptSize(file[n].text, goos)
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
		note += fmt.Sprintf("%d message(s) deferred to next turn (limit %d %s)", len(rest), maxPrompt(goos), promptUnit(goos))
	}
	return append([]entry(nil), batch...), append([]entry(nil), rest...), note
}

func orNotice(id string) string {
	if id == "" {
		return "(avis)"
	}
	return id
}

func cutMessage(e entry, budget int, goos string) entry {
	total := len([]rune(e.text))
	mark := func(n int) string {
		read := "odea read <thread>"
		if id, err := strconv.ParseInt(e.id, 10, 64); err == nil && id > 0 && e.thread != "" {
			read = fmt.Sprintf("odea read %s --since %d -n 1", e.thread, id-1)
		}
		if e.id == "" {
			return fmt.Sprintf("\n[… notice truncated at %d of %d chars]", n, total)
		}
		return fmt.Sprintf("\n[… msg %s truncated at %d of %d chars: `%s`]", e.id, n, total, read)
	}
	start := startThatHolds(e.text, budget-promptSize(mark(total), goos), goos)
	return entry{id: e.id, thread: e.thread, text: start + mark(len([]rune(start)))}
}
