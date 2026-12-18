package gemini

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// What becomes of a batch.
const (
	turnFailed   = iota // put back in the queue, new attempt later
	turnInFlight        // sent through ACP: the acknowledgement or the requeue follows in the background
	turnAbandon         // the conversation is ended: the batch is dropped, without acknowledgement
	turnWaiting         // a turn of the conversation is already running: put back in the queue, without failure
)

// resumeWait: the new attempt of a batch waiting for the end of a turn.
var resumeWait = 5 * time.Second

// finalRefusal: the failure comes from a guard rail (`contract.Refusal` — never
// gemini outside an approved project…); retrying only helps if the world changes (the
// directory becomes a repository again, provisioning approves again).
func finalRefusal(err error) bool {
	var rf *contract.Refusal
	return errors.As(err, &rf)
}

// noteBlockage: sets the block of a delivery refused by a guard rail; returns
// true on the change of state (the first time only), so that it is said and
// persisted only once while it lasts.
func (a *Agent) noteBlockage(c *conversation, err error) bool {
	a.mu.Lock()
	already := c.BlockedBy != ""
	if !already {
		c.BlockedBy, c.BlockedSince = err.Error(), nowISO()
	}
	a.mu.Unlock()
	if !already {
		a.journal("conversation %s: delivery blocked, session receives nothing further — %v", c.Key, err)
		a.persist()
	}
	return !already
}

// clearBlockage: the guard rail no longer refuses (the directory is a repository
// again…); returns true if a block was lifted, and says so.
func (a *Agent) clearBlockage(c *conversation) bool {
	a.mu.Lock()
	lifted := c.BlockedBy != ""
	if lifted {
		c.BlockedBy, c.BlockedSince = "", ""
	}
	a.mu.Unlock()
	if lifted {
		a.journal("conversation %s: delivery unblocked (guard no longer refuses)", c.Key)
		a.persist()
	}
	return lifted
}

// turn: a resume turn with this batch.
func (l *agentDelivery) turn(batch []entry) int {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return turnAbandon
	}
	folder, role := c.Folder, c.Role
	a.mu.Unlock()
	if a.busyForDelivery(c) {
		return turnWaiting
	}
	resumed := a.conversationOf(c)
	if resumed == "" {
		a.journal("conversation %s: cannot resume, no agy conversation attached", l.key)
		a.TurnFailed(l.key, false, "cannot resume, no agy conversation attached")
		return turnFailed
	}
	a.mu.Lock()
	id := *c
	a.mu.Unlock()
	if id.SID == 0 {
		id.SID = l.SessionID()
	}
	bin := a.binary("")
	if bin == "" {
		a.journal("conversation %s: agy not found, delivery deferred", l.key)
		a.TurnFailed(l.key, false, "agy not found, delivery deferred")
		return turnFailed
	}
	mainTree, _, err := a.chosenRepo(folder)
	if err != nil {
		if finalRefusal(err) {
			// guard rail — said once, not on every attempt.
			a.noteBlockage(c, err)
			a.TurnFailed(l.key, false, err.Error())
			return turnFailed
		}
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	if err := a.approved(mainTree); err != nil {
		if finalRefusal(err) {
			a.noteBlockage(c, err)
			a.TurnFailed(l.key, false, err.Error())
			return turnFailed
		}
		a.journal("conversation %s: resume deferred, %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.clearBlockage(c)
	name := id.Code
	if name == "" {
		name = fmt.Sprint(id.SID)
	}
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	var ids []string
	for _, e := range batch {
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	promptText := strings.Join(parts, "\n\n")
	if _, err := ACPCommand(bin, a.confArgs()); err != nil {
		a.journal("conversation %s : %v", l.key, err)
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	return l.acpTurn(c, bin, folder, role, promptText, ids, batch)
}

// CurrentTurn: contract.CurrentTurn — only reports a turn that really holds the
// messages on the machine until it ends (like `claude --resume -p` without a live
// channel). As long as the `PostInvocation` hook is in place in
// `<configFolder>/hooks.json`, messages enter in the middle of a turn as soon as
// the current step ends: announcing after 2 min of a long generation step "will be
// handed over at the end of the turn" was a false positive.
func (l *agentDelivery) CurrentTurn() (string, time.Time, bool) {
	a := l.tool
	if a.hooksInPlace() {
		return "", time.Time{}, false
	}
	a.mu.Lock()
	c := a.convs[l.key]
	sinceStr := ""
	if c != nil {
		sinceStr = c.TurnSince
	}
	a.mu.Unlock()
	if c == nil || !a.busyForDelivery(c) {
		return "", time.Time{}, false
	}
	since, err := time.Parse(time.RFC3339Nano, sinceStr)
	if err != nil {
		since = time.Now().UTC()
	}
	return l.key + ":" + sinceStr, since, true
}

// Blockage: contract.BlockableDelivery.
func (l *agentDelivery) Blockage() string {
	a := l.tool
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.convs[l.key]; c != nil && !c.Terminated {
		return c.BlockedBy
	}
	return ""
}

// Entered: the messages that entered since the last call.
func (l *agentDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.entered
	l.entered = nil
	return out
}

// Pulse: ended by Odea (end decided), or gone from
// `~/.gemini/antigravity-cli/conversations`.
func (l *agentDelivery) Pulse() (bool, string, bool) {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	finished := c == nil || c.Terminated
	inTurn := !finished && a.turnBusy(c)
	a.mu.Unlock()
	if finished {
		return false, "conversation " + l.key + " ended by Odea", true
	}
	conv := a.conversationOf(c)
	if conv == "" {
		if inTurn {
			return true, "first turn in progress", false
		}
		return false, "spawn " + l.key + ": first turn ended without an agy conversation to resume", false
	}
	if _, err := os.Stat(a.convsFolder); err != nil {
		return true, "agy conversations directory unreadable: conversation assumed alive", false
	}
	if machine.IsRegularFile(filepath.Join(a.convsFolder, conv+".db")) {
		if a.acpAlive(c) {
			return true, "conversation held by agy acp server", false
		}
		return true, "conversation resumed by connector (agy acp)", false
	}
	if inTurn || a.acpAlive(c) {
		return true, "session agy acp active", false
	}
	return false, "conversation " + conv + " missing from agy conversations", false
}

func (a *Agent) acpAlive(c *conversation) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	m := c.acp
	a.mu.Unlock()
	return m != nil && m.Alive()
}

func (l *agentDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

func (l *agentDelivery) Detail() string {
	return "by the machine connector: held by agy acp (session/prompt when idle or during a background task, " +
		"PostInvocation hook mid-turn)"
}

var (
	_ contract.CurrentTurn       = (*agentDelivery)(nil)
	_ contract.BlockableDelivery = (*agentDelivery)(nil)
)

func (l *agentDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

func (l *agentDelivery) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.tool.deliveries.Forget(l.key, l)
	return nil
}
