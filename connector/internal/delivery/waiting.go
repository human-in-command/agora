// A message held on the machine by a turn in progress, said in the thread. A
// tool that acknowledges at entry (Claude Code) keeps "remis, pas lu" as
// long as the message has not entered; when the session is busy with a turn
// the connector started (contract.CurrentTurn) and a message has been waiting
// for TurnWaitS, the connector writes a ⏳ line in its thread — one per
// thread and per turn (POST …/pending) — then, when all the messages of the
// line have entered, the session reacts ✅ on it (POST
// …/pending/<line>/delivered).
package delivery

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// TurnWaitS: the wait of a message, during a live turn, before the ⏳
// line.
const TurnWaitS = 120.0

// deposited: a dropped message, not yet entered (tool that acknowledges at
// entry).
type deposited struct {
	thread  string
	le      float64
	message bool // a message of a thread (neither trail entry, nor system line)
}

// turnWait: the ⏳ lines of a served session.
type turnWait struct {
	turn        string           // the turn of the threads already announced
	turnThreads map[string]bool  // threads announced during this turn
	announced   map[string]int64 // id → ⏳ line that quotes it
	remaining   map[int64]int    // line → its messages not yet entered
}

func (s *Served) noteDeposited(id string, d deposited) {
	if s.depositedList == nil {
		s.depositedList = map[string]deposited{}
	}
	s.depositedList[id] = d
}

// ToAnnounce: by thread, the messages (numeric ids, sorted) to quote in a ⏳
// line — dropped at least `seuil` seconds ago, never quoted yet, of a thread
// not yet announced during this turn. Pure.
func ToAnnounce(depositedList map[string]deposited, announced map[string]int64, turnThreads map[string]bool,
	now, threshold float64) map[string][]int64 {
	out := map[string][]int64{}
	for id, d := range depositedList {
		if !d.message || d.thread == "" || turnThreads[d.thread] || now-d.le < threshold {
			continue
		}
		if _, already := announced[id]; already {
			continue
		}
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			continue
		}
		out[d.thread] = append(out[d.thread], n)
	}
	for _, ids := range out {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	return out
}

// AnnounceWaits: for each session busy with a turn, the ⏳ line of the
// messages that have been waiting for it for TurnWaitS.
func (l *Deliverer) AnnounceWaits() {
	type batch struct {
		s        *Served
		turn     time.Time
		byThread map[string][]int64
	}
	l.mu.Lock()
	var servedList []*Served
	for _, s := range l.list() {
		if _, ack, _ := contract.Properties(l.Tools[s.Tool]); !s.closed && ack && len(s.depositedList) > 0 {
			servedList = append(servedList, s)
		}
	}
	l.mu.Unlock()
	now := l.Clock()
	var batches []batch
	for _, s := range servedList {
		t, ok := s.Delivery.(contract.CurrentTurn)
		if !ok {
			continue
		}
		turn, since, alive := t.CurrentTurn()
		if !alive {
			continue
		}
		l.mu.Lock()
		if s.waiting == nil {
			s.waiting = &turnWait{announced: map[string]int64{}, remaining: map[int64]int{}}
		}
		a := s.waiting
		if a.turn != turn {
			a.turn, a.turnThreads = turn, map[string]bool{}
		}
		byThread := ToAnnounce(s.depositedList, a.announced, a.turnThreads, now, TurnWaitS)
		// Announced before the call: a refusal (an older Agora, closed
		// thread) is not retried at each reading.
		for thread := range byThread {
			a.turnThreads[thread] = true
		}
		l.mu.Unlock()
		if len(byThread) > 0 {
			batches = append(batches, batch{s, since, byThread})
		}
	}
	for _, x := range batches {
		for thread, ids := range x.byThread {
			l.announce(x.s, thread, ids, x.turn)
		}
	}
}

func (l *Deliverer) announce(s *Served, thread string, ids []int64, since time.Time) {
	body := make([]any, len(ids))
	for i, n := range ids {
		body[i] = n
	}
	r, err := l.Call("POST", fmt.Sprintf("/api/v3/connector/sessions/%d/pending", s.SessionID),
		pyjson.O("message_ids", body, "since", since.UTC().Format(time.RFC3339)), 15*time.Second, 0)
	if err != nil {
		l.journal(fmt.Sprintf("⏳ line for session %d (thread %s) refused: %s", s.SessionID, thread, err))
		return
	}
	line, ok := pyjson.Int(pyjson.Obj(r).Get("line_id"))
	if !ok || line == 0 {
		return // closed thread: nothing written
	}
	l.mu.Lock()
	n := 0
	for _, id := range ids {
		k := strconv.FormatInt(id, 10)
		if _, waits := s.depositedList[k]; waits {
			s.waiting.announced[k] = line
			n++
		}
	}
	if n > 0 {
		s.waiting.remaining[line] = n
	}
	l.mu.Unlock()
	l.journal(fmt.Sprintf("⏳ line %d: session %d busy with a turn, %d message(s) in thread %s held",
		line, s.SessionID, len(ids), thread))
	if n == 0 {
		l.redeliver(s, []int64{line}) // entered during the call
	}
}

// enters: the id has just entered the session (l.mu held); returns the ⏳ line
// of which it was the last awaited message (0: none).
func (s *Served) enters(id string) int64 {
	delete(s.depositedList, id)
	if s.waiting == nil {
		return 0
	}
	line, ok := s.waiting.announced[id]
	if !ok {
		return 0
	}
	delete(s.waiting.announced, id)
	s.waiting.remaining[line]--
	if s.waiting.remaining[line] > 0 {
		return 0
	}
	delete(s.waiting.remaining, line)
	return line
}

// redeliver: the session's ✅ reaction on its delivered ⏳ lines.
func (l *Deliverer) redeliver(s *Served, lines []int64) {
	for _, line := range lines {
		_, err := l.Call("POST", fmt.Sprintf("/api/v3/connector/sessions/%d/pending/%d/delivered", s.SessionID, line),
			pyjson.O(), 15*time.Second, 0)
		if err != nil {
			l.journal(fmt.Sprintf("✅ on ⏳ line %d (session %d) refused: %s", line, s.SessionID, err))
			continue
		}
		l.journal(fmt.Sprintf("⏳ line %d: messages delivered to session %d", line, s.SessionID))
	}
}
