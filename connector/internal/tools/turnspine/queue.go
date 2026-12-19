package turnspine

// The shared delivery queue: the messages a conversation has to answer are
// batched, one turn per batch; a batch that fails is requeued with a
// backoff, a batch that enters marks its messages as entered. The
// acknowledgements are persisted on the conversation (`to_acknowledge`), so
// across a connector restart no message is lost and none is delivered twice.

import (
	"fmt"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/pyjson"
)

// Entry: one queued message.
type Entry struct {
	ID     string
	Thread string
	Text   string
}

// Queue outcomes (what the adapter's RunBatch reports).
const (
	TurnFailed = iota
	TurnEntered
	TurnAbandon
	TurnWaiting
	// TurnGaveUp: the batch is dropped — not requeued, not acknowledged. The
	// failure is on the session state (a withdrawn model); after a connector
	// restart the unacknowledged messages come back once.
	TurnGaveUp
)

// ResumeWait: how long to wait before re-pushing a batch that found the
// conversation busy.
var ResumeWait = 5 * time.Second

// backoff (pure): the delay before re-pushing a failed batch, from the
// retry facts of that failed turn alone. The table:
//   - transient with a requested delay: min(retryAfter, 5m)
//   - transient: 5s doubling per failure, capped at 10m
//   - a requested delay on any other failure (e.g. Retry-After on a 429):
//     honored as the provider asked, capped at 24h — a wrong header (a date
//     in ten years, a value in the wrong unit) must not sleep a session forever
//   - otherwise: 30s doubling per failure, capped at 10m
func backoff(failures int, retryAfter time.Duration, transient bool) time.Duration {
	if failures < 1 {
		failures = 1
	}
	switch {
	case transient && retryAfter > 0:
		return min(retryAfter, 5*time.Minute)
	case transient:
		return min(5*time.Second<<min(failures-1, 7), 10*time.Minute)
	case retryAfter > 0:
		return min(retryAfter, 24*time.Hour)
	default:
		return min(30*time.Second<<min(failures-1, 5), 10*time.Minute)
	}
}

// AckHooks: what the acknowledgement helpers need — the spine plus the
// conversation lookup and the queue registry (the embedded Core provides
// all of it).
type AckHooks[C Conv] interface {
	Spine[C]
	ConvFor(key string) C // call with the lock held
	Deliveries() *deliveries.Deliveries
}

// QueueHooks: what the shared queue needs from the adapter.
// BatchResult: what RunBatch reports for one batch — the queue outcome plus
// the retry facts the turn's own output carried. They travel with the
// result: no memory is kept on the spine, so one conversation's delay never
// applies to another.
type BatchResult struct {
	Outcome    int
	RetryAfter time.Duration // the delay the turn asked for (Retry-After), 0: none
	Transient  bool          // the tool reported a transient unavailability
}

type QueueHooks[C Conv] interface {
	AckHooks[C]
	// RunBatch: the adapter's turn for one batch (pre-flight, launch, fold
	// the result) — returns the outcome and the turn's retry facts.
	RunBatch(key string, batch []Entry) BatchResult
	// FitBatch: the adapter's prompt-size batching of the queued entries.
	FitBatch(file []Entry) (batch, waits []Entry, note string)
	Pulse(key string) (bool, string, bool)
	DetailText() string
}

// Queue: the shared batch queue of one conversation (contract.Delivery).
type Queue[C Conv] struct {
	hooks QueueHooks[C]
	key   string

	mu sync.Mutex
	// afterFunc is the timer behind the queue's re-pushes and reclaim waits.
	// Tests inject their own per queue (SetAfterFunc), never a package global:
	// another test's goroutines may still be reading while a test swaps it.
	afterFunc      func(time.Duration, func()) *time.Timer
	sid            int64
	file           []Entry
	entered        []string
	acked          map[string]bool // ids acknowledged (ResumeAcks): never given back to the queue, even once Entered() drained them
	handed         []handedEntry
	hands          int
	inProgress     bool
	restartPending bool
	closed         bool
	failures       int
	next           time.Time
}

// handedEntry: a batch handed to a turn in flight (the tool's mid-turn
// hook), entered once the hook confirms it.
type handedEntry struct {
	name  string
	at    time.Time
	wait  time.Duration
	batch []Entry
}

// InTurnHandoff: optional — a queue that can hand waiting entries to a turn
// in flight and take them for entered when the hook confirms them. *Queue
// implements it; an adapter with a mid-turn hook type-asserts it.
type InTurnHandoff interface {
	TakeInTurn(confirmWait time.Duration) (batch []Entry, hand string)
	ConfirmInTurn(hand string)
	// ReleaseInTurn: the batch was not seen entering the turn — back at the
	// head of the queue at once.
	ReleaseInTurn(hand string)
}

// MidTurnSteerer: optional on the adapter — a message that arrives while a turn
// runs is first offered to the tool's open input channel. True: the adapter took
// charge (it handed the waiting messages to the turn in flight); false: the
// normal queue goes on.
type MidTurnSteerer interface {
	SteerWaiting(key string) bool
}

// NewQueue: an empty queue for `key`.
func NewQueue[C Conv](h QueueHooks[C], key string) *Queue[C] {
	return &Queue[C]{hooks: h, key: key, afterFunc: time.AfterFunc}
}

// SetAfterFunc: inject this queue's timer factory (tests capture the callbacks
// instead of really waiting). Per queue, so no global is swapped under running
// goroutines of other tests.
func (q *Queue[C]) SetAfterFunc(f func(time.Duration, func()) *time.Timer) {
	q.mu.Lock()
	q.afterFunc = f
	q.mu.Unlock()
}

// SetSID: the Odea session number, when known.
func (q *Queue[C]) SetSID(sid int64) {
	q.mu.Lock()
	q.sid = sid
	q.mu.Unlock()
}

// Deliver: contract.Delivery — queue one message (deduplicated by id).
func (q *Queue[C]) Deliver(text string, msg map[string]any) error {
	id, thread := "", ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			id = pyjson.Str(v)
		}
		if v, ok := msg["fil"]; ok && pyjson.Truthy(v) {
			thread = pyjson.Str(v)
		}
	}
	if id != "" && AlreadyAcked(q.hooks, q.key, id) {
		q.mu.Lock()
		q.entered = append(q.entered, id)
		q.mu.Unlock()
		RemoveAck(q.hooks, q.key, id)
		return nil
	}
	q.mu.Lock()
	for _, e := range q.file {
		if id != "" && e.ID == id {
			q.mu.Unlock()
			return nil
		}
	}
	for _, e := range q.entered {
		if id != "" && e == id {
			q.mu.Unlock()
			return nil
		}
	}
	q.file = append(q.file, Entry{ID: id, Thread: thread, Text: text})
	q.mu.Unlock()
	if s, ok := q.hooks.(MidTurnSteerer); ok && s.SteerWaiting(q.key) {
		return nil
	}
	q.Restart()
	return nil
}

// withoutAcked: the entries minus the messages acknowledged meanwhile (q.mu held). A batch
// out of the queue (running, or handed to a turn) is not in `file`, where ResumeAcks looks:
// it is filtered when it comes back.
func (q *Queue[C]) withoutAcked(batch []Entry) []Entry {
	if len(q.acked) == 0 {
		return batch
	}
	kept := batch[:0:0]
	for _, e := range batch {
		if e.ID == "" || !q.acked[e.ID] {
			kept = append(kept, e)
		}
	}
	return kept
}

// Restart: (re)start the push loop in the background.
func (q *Queue[C]) Restart() { q.hooks.SpineInBackground(q.push) }

func (q *Queue[C]) push() {
	q.mu.Lock()
	q.reclaimLocked(time.Now())
	if q.inProgress {
		q.restartPending = true
		q.mu.Unlock()
		return
	}
	if q.closed || len(q.file) == 0 || time.Now().Before(q.next) {
		q.mu.Unlock()
		return
	}
	q.restartPending = false
	batch, waits, note := q.hooks.FitBatch(q.file)
	q.file = waits
	q.inProgress = true
	q.mu.Unlock()
	if note != "" {
		q.hooks.SpineJournal("conversation %s : %s", q.key, note)
	}
	r := q.hooks.RunBatch(q.key, batch)
	ok := r.Outcome != TurnFailed && r.Outcome != TurnWaiting
	q.mu.Lock()
	q.inProgress = false
	// What was acknowledged while the batch was out is not given back to the queue.
	batch = q.withoutAcked(batch)
	if r.Outcome == TurnWaiting && !q.closed {
		q.file = append(batch, q.file...)
		q.afterFunc(ResumeWait, q.push)
		if q.restartPending {
			q.restartPending = false
			q.Restart()
		}
	} else if r.Outcome == TurnGaveUp && !q.closed {
		// dropped, not requeued, not acknowledged; the failure is on the
		// session state and says what to do
		q.failures, q.next = 0, time.Time{}
	} else if !ok && !q.closed {
		q.file = append(batch, q.file...)
		d := backoff(q.failures+1, r.RetryAfter, r.Transient)
		q.failures++
		q.next = time.Now().Add(d)
		q.afterFunc(d, q.push)
	} else if r.Outcome == TurnEntered {
		q.failures, q.next = 0, time.Time{}
		for _, e := range batch {
			if e.ID != "" {
				q.entered = append(q.entered, e.ID)
			}
		}
	}
	rest := len(q.file) > 0 && ok
	q.mu.Unlock()
	if rest {
		q.Restart()
	}
}

// ResumeAcks: move the conversation's persisted acknowledgements into the
// queue (at (re)open, after a connector restart).
func (q *Queue[C]) ResumeAcks() {
	h := q.hooks
	h.SpineLock()
	c := h.ConvFor(q.key)
	ids := append([]string(nil), c.SpineAcks()...)
	if len(ids) > 0 {
		c.SetSpineAcks(nil)
	}
	h.SpineUnlock()
	if len(ids) == 0 {
		return
	}
	h.SpinePersist()
	taken := map[string]bool{}
	q.mu.Lock()
	for _, id := range ids {
		if id == "" || taken[id] {
			continue
		}
		taken[id] = true
		q.entered = append(q.entered, id)
		if q.acked == nil {
			q.acked = map[string]bool{}
		}
		q.acked[id] = true
	}
	if len(taken) > 0 {
		for i := range q.handed {
			q.handed[i].batch = q.withoutAcked(q.handed[i].batch)
		}
		rest := q.file[:0]
		for _, e := range q.file {
			if e.ID != "" && taken[e.ID] {
				continue
			}
			rest = append(rest, e)
		}
		q.file = rest
	}
	q.mu.Unlock()
}

// TakeInTurn: the waiting entries that fit, out of the queue and handed to
// the turn in flight: the batch, and the name under which the hook confirms
// them. Batches not confirmed within confirmWait go back at the head of the
// queue on the next push.
func (q *Queue[C]) TakeInTurn(confirmWait time.Duration) ([]Entry, string) {
	q.mu.Lock()
	q.reclaimLocked(time.Now())
	if q.closed || len(q.file) == 0 {
		q.mu.Unlock()
		return nil, ""
	}
	batch, rest, note := q.hooks.FitBatch(q.file)
	q.file = rest
	q.hands++
	hand := fmt.Sprintf("%d-%d", time.Now().UnixNano(), q.hands)
	q.handed = append(q.handed, handedEntry{name: hand, at: time.Now(), wait: confirmWait, batch: batch})
	af := q.afterFunc
	q.mu.Unlock()
	af(confirmWait, q.push)
	if note != "" {
		q.hooks.SpineJournal("conversation %s : %s", q.key, note)
	}
	return batch, hand
}

// ConfirmInTurn: the hook gave this batch to the turn: its messages have
// entered. A batch already taken back is ignored: it goes out again.
func (q *Queue[C]) ConfirmInTurn(hand string) {
	q.mu.Lock()
	n := -1
	for i, h := range q.handed {
		if h.name == hand {
			n = i
		}
	}
	if n < 0 {
		q.mu.Unlock()
		return
	}
	batch := q.handed[n].batch
	q.handed = append(q.handed[:n], q.handed[n+1:]...)
	for _, e := range batch {
		if e.ID != "" {
			q.entered = append(q.entered, e.ID)
		}
	}
	q.mu.Unlock()
	q.hooks.SpineJournal("conversation %s: %d message(s) delivered during the turn (mid-turn hook)", q.key, len(batch))
}

// DropSeen: the waiting entries whose message the turn's recorded events already
// show entered (a restart lost the hand): out of the queue, their ids returned —
// the caller acknowledges them. Nothing is sent twice.
func (q *Queue[C]) DropSeen(seen map[string]bool) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ids []string
	rest := q.file[:0:0]
	for _, e := range q.file {
		if e.ID != "" && seen[e.ID] {
			ids = append(ids, e.ID)
			continue
		}
		rest = append(rest, e)
	}
	q.file = rest
	return ids
}

// ReleaseInTurn: a handed batch the turn never showed it received goes back at
// the head of the queue now, and the queue is pushed again.
func (q *Queue[C]) ReleaseInTurn(hand string) {
	q.mu.Lock()
	for i, h := range q.handed {
		if h.name == hand {
			q.file = append(append([]Entry(nil), q.withoutAcked(h.batch)...), q.file...)
			q.handed = append(q.handed[:i], q.handed[i+1:]...)
			q.mu.Unlock()
			q.Restart()
			return
		}
	}
	q.mu.Unlock()
}

// reclaimLocked: the batches never confirmed, back at the head of the queue.
func (q *Queue[C]) reclaimLocked(now time.Time) {
	var waiting []handedEntry
	var back []Entry
	for _, h := range q.handed {
		if now.Sub(h.at) >= h.wait {
			back = append(back, q.withoutAcked(h.batch)...)
		} else {
			waiting = append(waiting, h)
		}
	}
	q.handed = waiting
	if len(back) > 0 {
		q.file = append(back, q.file...)
	}
}

// Acknowledge: persist the messages a turn entered, so a restarted connector
// reports them as entered (nothing lost) and never re-delivers them (nothing
// twice).
func Acknowledge[C Conv](h AckHooks[C], key string, ids []string) {
	clean := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return
	}
	h.SpineLock()
	c := h.ConvFor(key)
	c.SetSpineAcks(append(c.SpineAcks(), clean...))
	h.SpineUnlock()
	h.SpinePersist()
	if q, ok := h.Deliveries().ByKey(key).(*Queue[C]); ok {
		q.ResumeAcks()
	}
}

// AlreadyAcked: the message id is in the conversation's persisted
// acknowledgements.
func AlreadyAcked[C Conv](h AckHooks[C], key, id string) bool {
	if id == "" {
		return false
	}
	h.SpineLock()
	defer h.SpineUnlock()
	c := h.ConvFor(key)
	for _, x := range c.SpineAcks() {
		if x == id {
			return true
		}
	}
	return false
}

// RemoveAck: drop one persisted acknowledgement.
func RemoveAck[C Conv](h AckHooks[C], key, id string) {
	h.SpineLock()
	c := h.ConvFor(key)
	rest := c.SpineAcks()[:0]
	for _, x := range c.SpineAcks() {
		if x != id {
			rest = append(rest, x)
		}
	}
	c.SetSpineAcks(append([]string(nil), rest...))
	h.SpineUnlock()
	h.SpinePersist()
}

// Pending: how many messages are queued (test/observability accessor).
// InProgress: a delivery turn of this queue is in flight.
func (q *Queue[C]) InProgress() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.inProgress
}

func (q *Queue[C]) Pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.file)
}

// Entered: the messages that entered the session since the last call.
func (q *Queue[C]) Entered() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.entered
	q.entered = nil
	return out
}

// Pulse: contract.Delivery — delegated to the adapter (per-tool liveness).
func (q *Queue[C]) Pulse() (bool, string, bool) { return q.hooks.Pulse(q.key) }

// Refresh: contract.Delivery.
func (q *Queue[C]) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		q.mu.Lock()
		q.sid = sig.SessionID
		q.mu.Unlock()
	}
}

// Detail: contract.Delivery — delegated to the adapter.
func (q *Queue[C]) Detail() string { return q.hooks.DetailText() }

// SessionID: contract.Delivery.
func (q *Queue[C]) SessionID() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.sid
}

// Close: contract.Delivery.
func (q *Queue[C]) Close() error {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.hooks.Deliveries().Forget(q.key, q)
	return nil
}
