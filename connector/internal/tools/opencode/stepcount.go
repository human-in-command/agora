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
	return advanceTail(st, output[st.Offset:], final)
}

// advanceTail (pure): the bytes written after the state's offset, counted.
func advanceTail(st *counted, tail string, final bool) (*counted, Result) {
	if !final {
		tail = wholeLines(tail)
	}
	r := ParseOutput(tail)
	n := *st
	n.Offset += int64(len(tail))
	n.Steps += r.Steps
	return &n, r
}

// readTail: a turn's output file from an offset (bounded), with the size the
// file had; a file shorter than the offset says the turn was restarted.
func readTail(path string, offset int64) (string, int64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", 0, false
	}
	if offset > info.Size() {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", 0, false
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return "", 0, false
	}
	return string(b), info.Size(), true
}

// noteSettling: the Settling hook of the base — the key of the persisted turn a
// readopted fold is about to count, kept until that fold uses it.
func (a *Agent) noteSettling(c *conversation, ev *persistedTurn) {
	a.Mu.Lock()
	c.settling = turnKey(ev)
	c.settlingSteered, c.settlingErrs = nil, ""
	if ev != nil {
		c.settlingErrs = ev.Errors
	}
	if ev != nil && len(ev.Steered) > 0 {
		c.settlingSteered = map[string][]string{}
		for h, ids := range ev.Steered {
			c.settlingSteered[h] = append([]string(nil), ids...)
		}
	}
	a.Mu.Unlock()
}

// openCount: the count of a turn starts with the turn (its watcher, also after a
// restart): the state names this turn, so that the end of a turn finds its own
// state and never one of another turn.
func (a *Agent) openCount(c *conversation, ev *persistedTurn) {
	key := turnKey(ev)
	if c == nil || key == "" {
		return
	}
	a.Mu.Lock()
	opened := c.Counted == nil || c.Counted.Key != key
	if opened {
		c.Counted = &counted{Key: key}
	}
	a.Mu.Unlock()
	if opened {
		a.persist() // a restart before the first step still finds the turn's own state
	}
}

// countProgress: adds to the conversation the steps the turn's output has
// written since the last look. Called by the turn's watcher at each poll.
func (a *Agent) countProgress(c *conversation, ev *persistedTurn) {
	key := turnKey(ev)
	if c == nil || key == "" {
		return
	}
	a.openCount(c, ev)
	a.Mu.Lock()
	st := c.Counted
	a.Mu.Unlock()
	if st.Done {
		return
	}
	tail, size, ok := readTail(ev.Output, st.Offset)
	if !ok {
		return
	}
	base := st
	if st.Offset > size { // the output restarted: counted again from its start
		base = &counted{Key: key, Steps: st.Steps}
	}
	next, r := advanceTail(base, tail, false)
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

// settleCount: the end of a turn. The steps beyond what was counted are added,
// the turn is counted once if it had a step, and its count is closed: a second
// settling of the same turn (a restart between the settling and the erasing of
// the persisted turn) and a late look of the watcher add nothing. A count of
// ANOTHER turn (or none: the connector fell before the turn's count was opened,
// or the turn was already running when it was updated) means this turn was never
// counted: it is counted whole. `key` names the turn; "" (unknown) takes the open
// count there is.
func (a *Agent) settleCount(c *conversation, key, output string) {
	if c == nil {
		return
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	st := c.Counted
	switch {
	case key == "" && st != nil && st.Done:
		return // no turn named: never a recount
	case key == "" && st != nil:
		key = st.Key
	case st != nil && st.Key != key:
		st = nil
	case st != nil && st.Done:
		return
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
