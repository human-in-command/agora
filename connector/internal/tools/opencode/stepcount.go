package opencode

// Counting the steps of a turn while it runs. A step is one model call: its
// `step_finish` event carries the tokens it used. They are added to the
// conversation's total as the events are written, not when the turn ends, so a
// turn in progress is visible, an interrupted turn keeps the steps it finished,
// and each call lands in the minute it was made.
//
// The state of the count lives on the conversation (persisted): the turn it
// counts, how far into its output file it has read, and how many steps that was.
// The end of the turn (or its re-adoption after a restart of the connector)
// reads only what lies beyond that offset, so no step is ever counted twice.

import (
	"io"
	"os"
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// counted: how far the steps of one turn are in the conversation's total.
type counted struct {
	Key    string `json:"key"`    // the turn: its output file and start
	Offset int64  `json:"offset"` // bytes of the output already read (whole lines)
	Steps  int    `json:"steps"`  // steps already added to the total
	Done   bool   `json:"done,omitempty"`
}

// turnKey (pure): what names a turn across restarts.
func turnKey(ev *persistedTurn) string {
	if ev == nil || ev.Output == "" {
		return ""
	}
	return ev.Output + "|" + ev.StartedAt
}

// wholeLines (pure): the part of a chunk made of complete lines.
func wholeLines(chunk string) string {
	if i := strings.LastIndexByte(chunk, '\n'); i >= 0 {
		return chunk[:i+1]
	}
	return ""
}

// addSteps (pure): the usage of steps added to the total; the context follows
// the last step. Turns are counted once, at the end of the turn.
func addSteps(t *tokens, r Result, at string) *tokens {
	if r.Steps == 0 {
		return t
	}
	if t == nil {
		t = &tokens{}
	}
	t.Input += r.Usage.Input
	t.Output += r.Usage.Output
	t.CacheRead += r.Usage.CacheRead
	t.CacheWrite += r.Usage.CacheWrite
	t.Requests += r.Usage.Requests
	if r.Context > 0 {
		t.Context, t.ContextAt = r.Context, at
	}
	return t
}

// advance (pure): reads the output of a turn beyond what the state already
// counted. It returns the new state (reset when the output belongs to another
// turn or is shorter than what was read: a restarted attempt) and the Result of
// the part not yet counted. `final` also takes a last line without newline.
func advance(st *counted, key, output string, final bool) (*counted, Result) {
	if st == nil || st.Key != key || st.Offset > int64(len(output)) {
		st = &counted{Key: key}
	}
	rest := output[st.Offset:]
	if !final {
		rest = wholeLines(rest)
	}
	r := ParseOutput(rest)
	n := *st
	n.Offset += int64(len(rest))
	n.Steps += r.Steps
	return &n, r
}

// readOutput: a turn's output file whole (bounded).
func readOutput(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// countProgress: adds to the conversation the steps the turn's output has
// written since the last look. Called by the turn's watcher at each poll; its
// first call opens the count of the turn.
func (a *Agent) countProgress(c *conversation, ev *persistedTurn) {
	key := turnKey(ev)
	if c == nil || key == "" {
		return
	}
	a.Mu.Lock()
	st := c.Counted
	if st == nil || st.Key != key {
		st = &counted{Key: key}
		c.Counted = st
	}
	done := st.Done
	a.Mu.Unlock()
	if done {
		return
	}
	output, ok := readOutput(ev.Output)
	if !ok {
		return
	}
	next, r := advance(st, key, output, false)
	a.Mu.Lock()
	if c.Counted != st { // the end of the turn (or another look) got there first
		a.Mu.Unlock()
		return
	}
	c.Counted = next
	c.Tokens = addSteps(c.Tokens, r, turnspine.NowISO())
	a.Mu.Unlock()
	if r.Steps > 0 {
		a.persist()
	}
}

// settleCount: the end of a turn. The steps beyond what the watcher counted are
// added, the turn is counted once if it had a step, and its count is closed (a
// late look of the watcher adds nothing). Without an open count (the watcher
// never ran: a turn found dead at startup) the whole output is counted.
func (a *Agent) settleCount(c *conversation, output string) {
	if c == nil {
		return
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	st := c.Counted
	if st != nil && st.Done {
		st = nil
	}
	key := ""
	if st != nil {
		key = st.Key
	}
	next, r := advance(st, key, output, true)
	c.Tokens = addSteps(c.Tokens, r, turnspine.NowISO())
	if next.Steps > 0 {
		if c.Tokens == nil {
			c.Tokens = &tokens{}
		}
		c.Tokens.Turns++
	}
	next.Done = true
	c.Counted = next
}
