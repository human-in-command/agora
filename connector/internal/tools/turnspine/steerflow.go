package turnspine

// Mid-turn delivery, the part every tool shares: a message that arrives while a turn
// runs is handed to the turn in flight ("remis"), counts as received only once the
// turn's own record shows it ("vu"), and goes back to the queue if the turn ends
// without having shown it ("rendu"). Nothing is sent twice: what is handed and not yet
// seen is persisted with the turn, so a restarted connector finds it again.
//
// Only the transport differs from one tool to the next (an RPC command on a relay's
// socket for Pi, an HTTP post to the turn's server for OpenCode): it is a SteerPort.

import (
	"regexp"
	"sync"
	"time"
)

// SteerPort: the input channel of one turn in flight and the way to read what the
// turn has shown of the messages handed to it.
type SteerPort interface {
	// Send hands one text to the turn under the name of its hand; false when the turn no
	// longer takes input (nothing was sent).
	Send(hand, text string) bool
	// EnteredIDs: the Odea message ids the turn's record shows as entered, read afresh.
	EnteredIDs() map[string]bool
	// EnteredHands: the hands the turn's record shows as entered, read afresh.
	EnteredHands() map[string]bool
}

// Steered: a batch handed to a turn, waiting to be seen entering.
type Steered struct {
	Key string
	IDs []string
}

// HandBook: the hands of one turn sent and not yet seen.
type HandBook struct {
	mu      sync.Mutex
	pending map[string]*Steered
}

func NewHandBook() *HandBook { return &HandBook{pending: map[string]*Steered{}} }

func (b *HandBook) Add(hand string, s *Steered) {
	b.mu.Lock()
	b.pending[hand] = s
	b.mu.Unlock()
}

// Remove: the hand out of the book, what it held (nil if unknown).
func (b *HandBook) Remove(hand string) *Steered {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.pending[hand]
	delete(b.pending, hand)
	return s
}

// TakeAll: every pending hand, the book emptied.
func (b *HandBook) TakeAll() map[string]*Steered {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.pending
	b.pending = map[string]*Steered{}
	return out
}

// IDs: the message ids of the hands sent and not yet seen.
func (b *HandBook) IDs() map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]bool{}
	for _, s := range b.pending {
		for _, id := range s.IDs {
			out[id] = true
		}
	}
	return out
}

// Restore: the hands a previous connector sent and had not seen (read back from the
// persisted turn), expected in the record again.
func (b *HandBook) Restore(key string, hands map[string][]string) {
	b.mu.Lock()
	for hand, ids := range hands {
		b.pending[hand] = &Steered{Key: key, IDs: append([]string(nil), ids...)}
	}
	b.mu.Unlock()
}

// MarkerIDRe: the message ids that can travel in a hand marker.
var MarkerIDRe = regexp.MustCompile(`^[0-9A-Za-z_.-]+$`)

// SteerSpec: what a tool says of its messages.
type SteerSpec struct {
	// Header: the batch header of the conversation's name.
	Header func(name string) string
	// Text: the text handed to the turn — a marker the record echoes, the header, the messages.
	Text func(hand, header string, ids, texts []string) string
	// MarkerID: whether a message id can travel in a marker.
	MarkerID *regexp.Regexp
	// ConfirmWait: how long a handed batch waits to be seen before the queue takes it back.
	ConfirmWait time.Duration
}

// SteerWaiting: the waiting messages of `key` handed to its turn through `port`.
// True: the adapter took charge (nothing more for the queue to do now).
func SteerWaiting[C BaseConv](c *Core[C], key string, port SteerPort, book *HandBook, spec SteerSpec) bool {
	q, ok := c.Queues.ByKey(key).(InTurnHandoff)
	if !ok {
		return false
	}
	if qq, ok := q.(*Queue[C]); ok {
		// A message the turn's record already shows (a restart lost the queue's hand,
		// Odea delivers it again): entered, never sent a second time.
		if seen := port.EnteredIDs(); len(seen) > 0 {
			if ids := qq.DropSeen(seen); len(ids) > 0 {
				Acknowledge(c, key, ids)
			}
		}
		// A message handed to this turn and not yet seen (it enters at the end of the
		// running tool): never again either.
		if held := book.IDs(); len(held) > 0 {
			qq.DropSeen(held)
		}
	}
	batch, hand := q.TakeInTurn(spec.ConfirmWait)
	if len(batch) == 0 {
		return true
	}
	c.Mu.Lock()
	name := c.ConvFor(key).SpineCode()
	c.Mu.Unlock()
	if name == "" {
		name = c.Tool
	}
	var ids, texts []string
	for _, e := range batch {
		if e.ID != "" && spec.MarkerID.MatchString(e.ID) {
			ids = append(ids, e.ID)
		}
		texts = append(texts, e.Text)
	}
	book.Add(hand, &Steered{Key: key, IDs: ids})
	RecordSteered(c, key, hand, ids) // persisted before it is sent
	if !port.Send(hand, spec.Text(hand, spec.Header(name), ids, texts)) {
		book.Remove(hand)
		RecordSteered(c, key, hand, nil)
		q.ReleaseInTurn(hand)
		return false
	}
	c.SpineJournal("conversation %s: %d message(s) steered into the running turn (hand %s)", key, len(batch), hand)
	return true
}

// ConfirmHand: this hand showed in the turn's record — its messages have entered.
func ConfirmHand[C BaseConv](c *Core[C], book *HandBook, hand string) {
	if s := book.Remove(hand); s != nil {
		HandEntered(c, s, hand)
	}
}

// HandEntered: persisted (a restarted connector never delivers them again), then the
// queue's account closed.
func HandEntered[C BaseConv](c *Core[C], s *Steered, hand string) {
	RecordSteered(c, s.Key, hand, nil)
	Acknowledge(c, s.Key, s.IDs)
	if q, ok := c.Queues.ByKey(s.Key).(InTurnHandoff); ok {
		q.ConfirmInTurn(hand)
	}
}

// FinishSteers: the turn is over. The record decides for each hand still pending —
// seen: entered; not seen: back in the queue, for the next turn. (The record is read
// before anything is sent again: no duplicate.)
func FinishSteers[C BaseConv](c *Core[C], book *HandBook, port SteerPort) {
	pending := book.TakeAll()
	if len(pending) == 0 {
		return
	}
	// A record that is not complete (the end of the run could not be read, or the server
	// was still busy) decides nothing: the model may well have received the messages, and a
	// batch given back would start a new turn that shows them a second time. The hands are
	// therefore neither acknowledged nor given back here: they stay held by the queue,
	// which takes them back after the confirmation delay, and they stay in the turn's
	// persisted record. Duplicates are worse than a late redelivery.
	if cp, ok := port.(interface{ Complete() bool }); ok && !cp.Complete() {
		return
	}
	seen := port.EnteredHands()
	for hand, s := range pending {
		if seen[hand] {
			HandEntered(c, s, hand)
			continue
		}
		RecordSteered(c, s.Key, hand, nil)
		if q, ok := c.Queues.ByKey(s.Key).(InTurnHandoff); ok {
			q.ReleaseInTurn(hand)
		}
	}
}

// RecordSteered: the steered-and-unseen state lives in the turn's persisted record
// (ids nil: the hand is settled, out of it).
func RecordSteered[C BaseConv](c *Core[C], key, hand string, ids []string) {
	c.Mu.Lock()
	cv, ok := c.Convs[key]
	var ev *Persisted
	if ok {
		ev = cv.SpinePersisted()
	}
	if ev == nil {
		c.Mu.Unlock()
		return
	}
	if ids == nil {
		if _, held := ev.Steered[hand]; !held {
			c.Mu.Unlock()
			return
		}
		delete(ev.Steered, hand)
		if len(ev.Steered) == 0 {
			ev.Steered = nil
		}
	} else {
		if ev.Steered == nil {
			ev.Steered = map[string][]string{}
		}
		ev.Steered[hand] = append([]string(nil), ids...)
	}
	c.Mu.Unlock()
	c.SpinePersist()
}
