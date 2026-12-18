package gemini

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/pyjson"
)

type entry struct {
	id     string
	thread string // the pointer of a cut message
	text   string
}

type agentDelivery struct {
	tool *Agent
	key  string

	mu             sync.Mutex
	sid            int64
	file           []entry
	inFlight       map[string]int
	entered        []string
	acks           map[string]bool
	inProgress     bool
	restartPending bool // a wake-up arrived during a delivery turn: it is not lost
	closed         bool
	failures       int
	next           time.Time
}

// markEntered: records `ids` among the entered messages (without duplicates,
// even if the entry is observed first on the stream or by PostInvocation then at
// the end of the turn).
func (l *agentDelivery) markEntered(ids []string) {
	if len(ids) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.addEnteredLocked(ids)
}

// confirmACPEntry: marks `ids` as entered and resets the failure counter as
// soon as the real execution of an ACP prompt is confirmed.
func (l *agentDelivery) confirmACPEntry(ids []string) {
	l.mu.Lock()
	l.failures, l.next = 0, time.Time{}
	l.addEnteredLocked(ids)
	l.mu.Unlock()
}

func (l *agentDelivery) addInFlightLocked(batch []entry) {
	if l.inFlight == nil {
		l.inFlight = map[string]int{}
	}
	for _, e := range batch {
		if e.id != "" {
			l.inFlight[e.id]++
		}
	}
}

func (l *agentDelivery) removeInFlightLocked(batch []entry) {
	if len(l.inFlight) == 0 {
		return
	}
	for _, e := range batch {
		if e.id == "" {
			continue
		}
		if n := l.inFlight[e.id]; n <= 1 {
			delete(l.inFlight, e.id)
		} else {
			l.inFlight[e.id] = n - 1
		}
	}
}

func (l *agentDelivery) releaseInFlight(batch []entry) {
	l.mu.Lock()
	l.removeInFlightLocked(batch)
	l.mu.Unlock()
}

func (l *agentDelivery) addEnteredLocked(ids []string) {
	if l.acks == nil {
		l.acks = map[string]bool{}
	} else if len(l.acks) > 512 {
		l.acks = map[string]bool{}
	}
	for _, id := range ids {
		if id == "" || l.acks[id] {
			continue
		}
		l.acks[id] = true
		l.entered = append(l.entered, id)
	}
}

// takeInTurn: called by `odea cale gemini apres-invocation` during a turn in
// progress — takes off the queue the batch that fits, marks its messages as entered
// at once and returns the text to inject (`""`: nothing waiting).
func (l *agentDelivery) takeInTurn(c *conversation) string {
	a := l.tool
	l.mu.Lock()
	if l.closed || len(l.file) == 0 {
		l.mu.Unlock()
		return ""
	}
	rawBatch, waits, note := batchThatFits(l.file, batchBudget(a.goos), a.goos)
	l.file = waits
	var batch []entry
	var ids []string
	for _, e := range rawBatch {
		if e.id != "" && l.acks[e.id] {
			continue
		}
		batch = append(batch, e)
		if e.id != "" {
			ids = append(ids, e.id)
		}
	}
	if len(batch) == 0 {
		l.mu.Unlock()
		return ""
	}
	l.failures, l.next = 0, time.Time{}
	l.addEnteredLocked(ids)
	sid := l.sid
	l.mu.Unlock()
	a.noteACPInjection(c)
	if note != "" {
		a.journal("conversation %s : %s", l.key, note)
	}
	a.mu.Lock()
	name := c.Code
	if c.SID > 0 {
		sid = c.SID
	}
	a.mu.Unlock()
	if name == "" {
		name = fmt.Sprint(sid)
	}
	parts := make([]string, 0, 1+len(batch))
	parts = append(parts, batchHeader(name))
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	a.journal("conversation %s: %d message(s) delivered mid-turn (PostInvocation hook)", l.key, len(batch))
	return strings.Join(parts, "\n\n")
}

// isBusy: an active model turn is already running on this conversation (false
// when an ACP session/prompt is only waiting for a background task).
func (a *Agent) isBusy(key string) bool {
	a.mu.Lock()
	c := a.convs[key]
	a.mu.Unlock()
	return a.busyForDelivery(c)
}

func (l *agentDelivery) Deliver(text string, msg map[string]any) error {
	id, thread := "", ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			id = pyjson.Str(v)
		}
		if v, ok := msg["fil"]; ok && pyjson.Truthy(v) {
			thread = pyjson.Str(v)
		}
	}
	if id != "" && l.tool.alreadyAcked(l.key, id) {
		l.markEntered([]string{id})
		l.tool.removeAck(l.key, id)
		return nil
	}
	l.mu.Lock()
	if id != "" && (l.acks[id] || l.inFlight[id] > 0) {
		l.mu.Unlock()
		return nil
	}
	for _, e := range l.file {
		if id != "" && e.id == id {
			l.mu.Unlock()
			return nil
		}
	}
	for _, e := range l.entered {
		if id != "" && e == id {
			l.mu.Unlock()
			return nil
		}
	}
	l.file = append(l.file, entry{id, thread, text})
	l.mu.Unlock()
	l.restart()
	return nil
}

// inBackground: work of the agent outside the call that triggered it, counted in
// a.travaux.
func (a *Agent) inBackground(f func()) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		f()
	}()
}

// restart: a delivery attempt, in the background.
func (l *agentDelivery) restart() { l.tool.inBackground(l.push) }

// failureWait: the initial delay before a new attempt after a failed turn
// (doubled on each consecutive failure up to 10 min).
var failureWait = 30 * time.Second

func (l *agentDelivery) filterUnackedLocked(batch []entry) []entry {
	alreadyQueued := map[string]bool{}
	for _, e := range l.file {
		if e.id != "" {
			alreadyQueued[e.id] = true
		}
	}
	var redeliver []entry
	seen := map[string]bool{}
	for _, e := range batch {
		if e.id != "" {
			if l.acks[e.id] || alreadyQueued[e.id] || seen[e.id] {
				continue
			}
			seen[e.id] = true
		}
		redeliver = append(redeliver, e)
	}
	return redeliver
}

func (l *agentDelivery) requeueLocked(batch []entry) time.Duration {
	if l.closed {
		return 0
	}
	redeliver := l.filterUnackedLocked(batch)
	if len(redeliver) == 0 {
		return 0
	}
	l.file = append(redeliver, l.file...)
	l.failures++
	d := failureWait << min(l.failures-1, 5)
	d = min(d, 10*time.Minute)
	l.next = time.Now().Add(d)
	return d
}

// failInFlightACP: releases the in-flight state of an ACP batch that failed
// asynchronously and, if its messages had not entered yet, puts them back at the
// head of the queue atomically with exponential backoff.
func (l *agentDelivery) failInFlightACP(batch []entry, alreadyEntered bool) {
	l.mu.Lock()
	l.removeInFlightLocked(batch)
	var d time.Duration
	if !alreadyEntered {
		d = l.requeueLocked(batch)
	}
	l.mu.Unlock()
	if d > 0 {
		time.AfterFunc(d, l.push)
	}
}

// push: a resume turn for what is waiting, if there is not one already. The
// batch is what fits within the limit (batchThatFits); the rest waits at the head of
// the queue for the next turn, and only what went out is acknowledged.
func (l *agentDelivery) push() {
	l.mu.Lock()
	if l.inProgress {
		// A delivery turn is in flight: it may have seen "first turn in progress" just
		// before the latter finished. This wake-up (the end of the first turn, a new
		// message) is entrusted to it, so that it retries when it ends rather than after
		// resumeWait.
		l.restartPending = true
		l.mu.Unlock()
		return
	}
	if l.closed || len(l.file) == 0 || time.Now().Before(l.next) {
		l.mu.Unlock()
		return
	}
	// If a turn is already running (first turn or re-adopted turn), keep the queue
	// intact: the next PostInvocation hook will take it in the middle of the turn, and
	// the end of the turn will restart pousser() as a fallback.
	if l.tool.isBusy(l.key) {
		l.mu.Unlock()
		time.AfterFunc(resumeWait, l.push)
		return
	}
	l.restartPending = false
	batch, waits, note := batchThatFits(l.file, batchBudget(l.tool.goos), l.tool.goos)
	l.file = waits
	l.addInFlightLocked(batch)
	l.inProgress = true
	l.mu.Unlock()
	if note != "" {
		l.tool.journal("conversation %s : %s", l.key, note)
	}
	r := l.turn(batch)
	ok := r != turnFailed && r != turnWaiting
	var failureDelay time.Duration
	l.mu.Lock()
	l.inProgress = false
	if r != turnInFlight {
		l.removeInFlightLocked(batch)
	}
	if r == turnWaiting && !l.closed {
		// The first turn is still running: the batch waits for its end (which restarts
		// delivery), and a new attempt without penalty just in case.
		redeliver := l.filterUnackedLocked(batch)
		if len(redeliver) > 0 {
			l.file = append(redeliver, l.file...)
		}
		time.AfterFunc(resumeWait, l.push)
		if l.restartPending {
			l.restartPending = false
			l.restart()
		}
	} else if !ok && !l.closed {
		failureDelay = l.requeueLocked(batch)
	}
	rest := len(l.file) > 0 && (ok || l.restartPending)
	l.restartPending = false
	l.mu.Unlock()
	if failureDelay > 0 {
		time.AfterFunc(failureDelay, l.push)
	}
	if rest {
		l.restart()
	}
}
