package pi

// Prompt sizing lives in the shared spine (tools/turnspine/prompt.go); this
// file keeps the pi names as thin wrappers over the spine's Entry.

import (
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// shortSheet: the short welcome sheet of the session, "" if unreachable.
func (a *Agent) shortSheet(sid int64) string {
	a.Mu.Lock()
	read := a.sheet
	a.Mu.Unlock()
	if read == nil || sid <= 0 {
		return ""
	}
	t, err := read(sid, true)
	if err != nil {
		a.SpineJournal("session %d: short sheet unreachable (%v)", sid, err)
		return ""
	}
	return strings.TrimSpace(t)
}

// entry: one queued message, in the pi prompt batching's terms.
type entry struct {
	id     string
	thread string
	text   string
}

func toSpine(in []entry) []turnspine.Entry {
	out := make([]turnspine.Entry, len(in))
	for i, e := range in {
		out[i] = turnspine.Entry{ID: e.id, Thread: e.thread, Text: e.text}
	}
	return out
}

func fromSpine(in []turnspine.Entry) []entry {
	out := make([]entry, len(in))
	for i, e := range in {
		out[i] = entry{id: e.ID, thread: e.Thread, text: e.Text}
	}
	return out
}

func maxPrompt(goos string) int              { return turnspine.MaxPrompt(goos) }
func promptSize(text, goos string) int       { return turnspine.PromptSize(text, goos) }
func promptUnit(goos string) string          { return turnspine.PromptUnit(goos) }
func cleanPrompt(text string) string         { return turnspine.CleanPrompt(text) }
func resendBrief(t, b int64) string          { return turnspine.ResendBrief(t, b) }
func joinPrompt(w, i string) string          { return turnspine.JoinPrompt(w, i) }
func joinWelcome(ident, sheet string) string { return turnspine.JoinWelcome(ident, sheet) }
func batchHeader(name string) string         { return turnspine.BatchHeader(name) }
func batchBudget(goos string) int            { return turnspine.BatchBudget(goos) }
func orNotice(id string) string              { return turnspine.OrNotice(id) }
func startThatHolds(text string, n int, goos string) string {
	return turnspine.StartThatHolds(text, n, goos)
}

// firstPrompt (pure): fits welcome + instruction within the OS prompt limit.
func firstPrompt(welcome string, short func() string, instruction, resend, goos string) (string, string) {
	return turnspine.FirstPrompt(welcome, short, instruction, resend, goos)
}

// batchThatFits (pure): prefix of `file` that fits within `budget`, plus the rest.
func batchThatFits(file []entry, budget int, goos string) (batch, rest []entry, note string) {
	b, r, n := turnspine.BatchThatFits(toSpine(file), budget, goos)
	return fromSpine(b), fromSpine(r), n
}

func cutMessage(e entry, budget int, goos string) entry {
	c := turnspine.CutMessage(turnspine.Entry{ID: e.id, Thread: e.thread, Text: e.text}, budget, goos)
	return entry{id: c.ID, thread: c.Thread, text: c.Text}
}
