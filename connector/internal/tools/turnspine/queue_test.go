package turnspine

import (
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
)

// fakeConv: a conversation record for the queue tests.
type fakeConv struct {
	key     string
	term    bool
	acks    []string
	pers    *Persisted
	turn    Turn
	awaits  bool
	pending bool
	since   string
	end     string
}

func (c *fakeConv) SpineKey() string {
	if c == nil {
		return ""
	}
	return c.key
}
func (c *fakeConv) SpineName() string     { return c.SpineKey() }
func (c *fakeConv) SpineTerminated() bool { return c == nil || c.term }
func (c *fakeConv) SpineTurn() Turn {
	if c == nil {
		return nil
	}
	return c.turn
}
func (c *fakeConv) SetSpineTurn(t Turn) {
	if c != nil {
		c.turn = t
	}
}
func (c *fakeConv) SpinePersisted() *Persisted {
	if c == nil {
		return nil
	}
	return c.pers
}
func (c *fakeConv) SetSpinePersisted(p *Persisted) {
	if c != nil {
		c.pers = p
	}
}
func (c *fakeConv) SpineAwaitsFirst() bool { return c != nil && c.awaits }
func (c *fakeConv) SetSpineAwaitsFirst(v bool) {
	if c != nil {
		c.awaits = v
	}
}
func (c *fakeConv) SpineFirstPending() bool { return c == nil || c.pending }
func (c *fakeConv) SetSpineTurnSince(s string) {
	if c != nil {
		c.since = s
	}
}
func (c *fakeConv) SetSpineTurnEnd(s string) {
	if c != nil {
		c.end = s
	}
}
func (c *fakeConv) SpineAcks() []string {
	if c == nil {
		return nil
	}
	return c.acks
}
func (c *fakeConv) SetSpineAcks(ids []string) {
	if c != nil {
		c.acks = ids
	}
}

// fakeHooks: the adapter side of the queue, faked.
type fakeHooks struct {
	mu         sync.Mutex
	convs      map[string]*fakeConv
	deliv      deliveries.Deliveries
	outcome    int
	retryAfter time.Duration
	transient  bool
	batches    [][]Entry
	now        string
}

func newFakeHooks() *fakeHooks {
	return &fakeHooks{convs: map[string]*fakeConv{}, outcome: TurnEntered, now: "2026-01-02T03:04:05Z"}
}

func (h *fakeHooks) SpineLock()                     { h.mu.Lock() }
func (h *fakeHooks) SpineUnlock()                   { h.mu.Unlock() }
func (h *fakeHooks) SpineJournal(string, ...any)    {}
func (h *fakeHooks) SpineInBackground(fn func())    { fn() } // synchronous: deterministic
func (h *fakeHooks) SpinePersist()                  {}
func (h *fakeHooks) SpineGoos() string              { return "linux" }
func (h *fakeHooks) SpineMachine() contract.Machine { return nil }
func (h *fakeHooks) SpineFollowStep() time.Duration { return time.Millisecond }
func (h *fakeHooks) SpineTurnsRoot() string         { return "/tmp/turns" }
func (h *fakeHooks) SpineOffService() func([]string, string) []string {
	return nil
}
func (h *fakeHooks) SpineWrap() func([]string, *[]string) []string {
	return func(argv []string, _ *[]string) []string { return argv }
}
func (h *fakeHooks) SpineStart() func([]string, string, []string) (Turn, error) {
	return nil
}
func (h *fakeHooks) SpineLaunchFile() func([]string, string, []string, string, string) (Turn, error) {
	return nil
}
func (h *fakeHooks) SpineConvs() []*fakeConv {
	l := make([]*fakeConv, 0, len(h.convs))
	for _, c := range h.convs {
		l = append(l, c)
	}
	return l
}
func (h *fakeHooks) ConvFor(key string) *fakeConv                                  { return h.convs[key] }
func (h *fakeHooks) SpineNowISO() string                                           { return h.now }
func (h *fakeHooks) SpineRenderFirst(*fakeConv, string, string, time.Time, string) {}
func (h *fakeHooks) SpineRenderReadopted(*fakeConv, *Persisted, string, string, time.Time) {
}
func (h *fakeHooks) SpineRestartDelivery(string) {}
func (h *fakeHooks) SpineAfterFirst(*fakeConv)   {}
func (h *fakeHooks) SpineAfterTurn(*fakeConv)    {}
func (h *fakeHooks) RunBatch(_ string, batch []Entry) BatchResult {
	h.batches = append(h.batches, append([]Entry(nil), batch...))
	return BatchResult{Outcome: h.outcome, RetryAfter: h.retryAfter, Transient: h.transient}
}
func (h *fakeHooks) FitBatch(file []Entry) ([]Entry, []Entry, string) {
	return append([]Entry(nil), file...), nil, ""
}
func (h *fakeHooks) Pulse(string) (bool, string, bool)  { return true, "ok", false }
func (h *fakeHooks) DetailText() string                 { return "fake" }
func (h *fakeHooks) Deliveries() *deliveries.Deliveries { return &h.deliv }

func TestQueueDeliverDedupsAndEnters(t *testing.T) {
	t.Parallel()
	h := newFakeHooks()
	h.convs["k"] = &fakeConv{key: "k"}
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	if err := q.Deliver("m1", map[string]any{"id": "1", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	if len(h.batches) != 1 || len(h.batches[0]) != 1 || h.batches[0][0].ID != "1" {
		t.Fatalf("one batch of one entry: %+v", h.batches)
	}
	// the same id again before Entered() is consumed: not queued again
	if err := q.Deliver("m1 again", map[string]any{"id": "1", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	if q.Pending() != 0 || len(h.batches) != 1 {
		t.Fatalf("delivered twice: pending=%d batches=%d", q.Pending(), len(h.batches))
	}
	if got := q.Entered(); len(got) != 1 || got[0] != "1" {
		t.Fatalf("entered: %v", got)
	}
	if got := q.Entered(); len(got) != 0 {
		t.Fatalf("entered twice: %v", got)
	}
}

// Across a connector restart, a persisted acknowledgement is resumed into the
// reopened queue: the message is reported entered, not lost.
func TestQueueAckNotLostAcrossRestart(t *testing.T) {
	t.Parallel()
	h := newFakeHooks()
	h.convs["k"] = &fakeConv{key: "k", acks: []string{"17"}} // to_acknowledge on disk
	// "restart": a fresh queue and a fresh registry, same persisted state
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	q.ResumeAcks()
	if got := q.Entered(); len(got) != 1 || got[0] != "17" {
		t.Fatalf("the ack was lost: %v", got)
	}
	if len(h.convs["k"].acks) != 0 {
		t.Fatalf("acks not consumed: %v", h.convs["k"].acks)
	}
	// no queue open (connector down): the ack stays persisted on disk
	h2 := newFakeHooks()
	h2.convs["k"] = &fakeConv{key: "k"}
	Acknowledge(h2, "k", []string{"18", "18", ""})
	if got := h2.convs["k"].acks; len(got) != 1 || got[0] != "18" {
		t.Fatalf("ack not persisted (deduped): %v", got)
	}
	// the restart: a fresh queue resumes it
	q2 := NewQueue(h2, "k")
	h2.deliv.Keep("k", q2)
	q2.ResumeAcks()
	if got := q2.Entered(); len(got) != 1 || got[0] != "18" {
		t.Fatalf("the new ack was lost: %v", got)
	}
	// with a queue open, the ack is consumed at once
	Acknowledge(h, "k", []string{"19"})
	if got := q.Entered(); len(got) != 1 || got[0] != "19" {
		t.Fatalf("live ack not consumed: %v", got)
	}
}

// Across a connector restart, a message already acknowledged is not delivered
// again: Deliver dedups on the resumed (or still pending) ack and never
// queues it.
func TestQueueAckNotDeliveredTwiceAcrossRestart(t *testing.T) {
	t.Parallel()
	// resumed into the reopened queue, not yet consumed by Entered()
	h := newFakeHooks()
	h.convs["k"] = &fakeConv{key: "k", acks: []string{"17"}}
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	q.ResumeAcks()
	// the server re-delivers the same message after the restart
	if err := q.Deliver("17 again", map[string]any{"id": "17", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	if q.Pending() != 0 || len(h.batches) != 0 {
		t.Fatalf("delivered twice: pending=%d batches=%d", q.Pending(), len(h.batches))
	}
	// ack still pending (queue not opened yet): Deliver same id
	h2 := newFakeHooks()
	h2.convs["k"] = &fakeConv{key: "k", acks: []string{"20"}}
	q2 := NewQueue(h2, "k")
	h2.deliv.Keep("k", q2)
	if err := q2.Deliver("20", map[string]any{"id": "20"}); err != nil {
		t.Fatal(err)
	}
	if q2.Pending() != 0 || len(h2.batches) != 0 {
		t.Fatalf("delivered twice (pending ack): pending=%d batches=%d", q2.Pending(), len(h2.batches))
	}
	if len(h2.convs["k"].acks) != 0 {
		t.Fatalf("ack not removed: %v", h2.convs["k"].acks)
	}
}

func TestQueueRequeuesOnFailure(t *testing.T) {
	t.Parallel()
	h := newFakeHooks()
	h.outcome = TurnFailed
	h.convs["k"] = &fakeConv{key: "k"}
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	if err := q.Deliver("m", map[string]any{"id": "9"}); err != nil {
		t.Fatal(err)
	}
	if len(h.batches) != 1 {
		t.Fatalf("the batch ran once: %d", len(h.batches))
	}
	if q.Pending() != 1 {
		t.Fatalf("the failed batch was not requeued: pending=%d", q.Pending())
	}
	_ = q.Close() // the backoff timer must not push after close
}

// The retry facts travel with the batch result: a turn that asked for a
// three-hour delay sets the queue's next push three hours out, and counts one
// failure (the progression keeps growing on later failures).
func TestQueueHonorsTheTurnsOwnRetryFacts(t *testing.T) {
	t.Parallel()
	h := newFakeHooks()
	h.outcome = TurnFailed
	h.retryAfter = 3 * time.Hour
	h.convs["k"] = &fakeConv{key: "k"}
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	if err := q.Deliver("m", map[string]any{"id": "9"}); err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	next, failures := q.next, q.failures
	q.mu.Unlock()
	if failures != 1 {
		t.Fatalf("failures = %d, want 1 (a requested delay still counts)", failures)
	}
	if d := time.Until(next); d < 3*time.Hour-time.Minute || d > 3*time.Hour {
		t.Fatalf("next push in %s, want about 3h (the turn's own requested delay)", d)
	}
	_ = q.Close()
}

// TurnGaveUp: the batch is dropped — not requeued, not acknowledged — and
// the failure counter resets. After a restart the unacknowledged ids come
// back once, which is the single allowed attempt.
func TestQueueGaveUpDropsBatch(t *testing.T) {
	t.Parallel()
	h := newFakeHooks()
	h.outcome = TurnGaveUp
	h.convs["k"] = &fakeConv{key: "k"}
	q := NewQueue(h, "k")
	h.deliv.Keep("k", q)
	if err := q.Deliver("m", map[string]any{"id": "9", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	if len(h.batches) != 1 {
		t.Fatalf("the batch ran once: %d", len(h.batches))
	}
	if q.Pending() != 0 {
		t.Fatalf("a gave-up batch must not be requeued: pending=%d", q.Pending())
	}
	if got := q.Entered(); len(got) != 0 {
		t.Fatalf("a gave-up batch is not acknowledged: %v", got)
	}
	// a later deliver works normally again (failures reset, no backoff wait)
	h.outcome = TurnEntered
	if err := q.Deliver("m2", map[string]any{"id": "10", "fil": "42"}); err != nil {
		t.Fatal(err)
	}
	if len(h.batches) != 2 || q.Pending() != 0 {
		t.Fatalf("after a gave-up batch the queue runs normally: batches=%d pending=%d", len(h.batches), q.Pending())
	}
	_ = q.Close()
}

// ackingHooks: a batch whose run acknowledges a message WHILE it is out of the queue (the
// launch brief acknowledged as the first delivery tries to start a turn); `drain` calls
// Entered() right after, as the reporting loop does.
type ackingHooks struct {
	*fakeHooks
	ack   string
	drain bool
	q     *Queue[*fakeConv]
	done  bool
}

func (h *ackingHooks) RunBatch(key string, batch []Entry) BatchResult {
	if !h.done {
		h.done = true
		Acknowledge[*fakeConv](h, key, []string{h.ack})
		if h.drain {
			h.q.Entered()
		}
	}
	return h.fakeHooks.RunBatch(key, batch)
}

func ackedWhileOut(t *testing.T, outcome int, drain bool) (*ackingHooks, *Queue[*fakeConv]) {
	t.Helper()
	h := &ackingHooks{fakeHooks: newFakeHooks(), ack: "1", drain: drain}
	h.outcome = outcome
	h.convs["k"] = &fakeConv{key: "k"}
	q := NewQueue[*fakeConv](h, "k")
	h.q = q
	q.SetAfterFunc(func(time.Duration, func()) *time.Timer { return nil })
	h.deliv.Keep("k", q)
	return h, q
}

// The brief is acknowledged while its batch is out: whether the turn is busy or failed, whether
// Entered() was drained meanwhile, only the unacknowledged messages come back, in order.
func TestQueueDoesNotGiveBackWhatWasAcknowledgedMeanwhile(t *testing.T) {
	t.Parallel()
	for _, outcome := range []int{TurnWaiting, TurnFailed} {
		for _, drain := range []bool{false, true} {
			h, q := ackedWhileOut(t, outcome, drain)
			// one delivery, one batch: the brief, a message without id, a message after it
			q.mu.Lock()
			q.file = []Entry{{ID: "1", Text: "brief"}, {Text: "no id"}, {ID: "2", Text: "joined"}}
			q.mu.Unlock()
			q.push()
			if len(h.batches) != 1 || len(h.batches[0]) != 3 {
				t.Fatalf("one batch of three: %v", h.batches)
			}
			q.mu.Lock()
			var got []string
			for _, e := range q.file {
				got = append(got, e.Text)
			}
			q.mu.Unlock()
			if strings.Join(got, "|") != "no id|joined" {
				t.Fatalf("outcome %d drain %v: %v", outcome, drain, got)
			}
		}
	}
}

// A batch handed to a turn in flight and acknowledged meanwhile does not come back doubled,
// whether released or reclaimed.
func TestQueueHandedBatchDropsAcknowledged(t *testing.T) {
	t.Parallel()
	for _, reclaim := range []bool{false, true} {
		h := newFakeHooks()
		h.convs["k"] = &fakeConv{key: "k"}
		q := NewQueue[*fakeConv](h, "k")
		q.SetAfterFunc(func(time.Duration, func()) *time.Timer { return nil })
		h.deliv.Keep("k", q)
		q.mu.Lock()
		q.file = []Entry{{ID: "1", Text: "brief"}, {ID: "2", Text: "joined"}}
		q.mu.Unlock()
		batch, hand := q.TakeInTurn(time.Nanosecond)
		if len(batch) != 2 {
			t.Fatal(batch)
		}
		Acknowledge[*fakeConv](h, "k", []string{"1"})
		q.Entered() // drained: the trace must stay
		if reclaim {
			q.mu.Lock()
			q.reclaimLocked(time.Now().Add(time.Second))
			q.mu.Unlock()
		} else {
			h.outcome = TurnWaiting
			q.ReleaseInTurn(hand)
		}
		q.mu.Lock()
		var got []string
		for _, e := range q.file {
			got = append(got, e.ID)
		}
		q.mu.Unlock()
		if strings.Join(got, ",") != "2" {
			t.Fatalf("reclaim=%v: %v", reclaim, got)
		}
	}
}
