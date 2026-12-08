// The stream: Agora's long poll, per served session, and its loop.
package delivery

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// -- the stream ------------------------------------------------------------

// Request follows `demande`: what the stream asks for a session.
func (l *Deliverer) Request(s *Served) *pyjson.Object {
	tool := l.Tools[s.Tool]
	listener, _, _ := contract.Properties(tool)
	if !listener && l.WatchUp != nil && l.WatchUp(s.Tool, s.Key) {
		// The idle watch holds its connection to the service: the session is
		// listening (the watch itself no longer beats to Agora).
		listener = true
	}
	if r, ok := tool.(contract.ConnectorWakeup); ok && !listener && r.WokenByConnector(s.Key) {
		// the connector restarts it itself (spawned ZCode).
		listener = true
	}
	currentState := "alive_idle"
	if t, ok := tool.(contract.ReadsTurnState); ok && listener {
		func() {
			defer func() {
				if r := recover(); r != nil {
					l.journal(fmt.Sprintf("ReadTurnState(%s): recovered panic (%v)", s.Key, r))
				}
			}()
			if inTurn, known, err := t.ReadTurnState(s.Session); err == nil && known && inTurn {
				currentState = "alive_busy"
			}
		}()
	}
	var after any
	if s.After != "" {
		after = s.After
	}
	d := pyjson.O("session_id", s.SessionID, "after", after, "listening", listener, "state", currentState)
	if b, ok := s.Delivery.(contract.BlockableDelivery); ok {
		// said at each call, "" included — the block is thus lifted even
		// after a restart of the connector or an outage.
		d.Set("blocked", boundBlockage(b.Blockage()))
	}
	return d
}

// maxBlockage: the server's bound on `blocked`; beyond it, the
// whole call of the stream would be refused.
const maxBlockage = 200

func boundBlockage(reason string) string {
	r := []rune(strings.Join(strings.Fields(reason), " "))
	if len(r) > maxBlockage {
		r = append(r[:maxBlockage-1], '…')
	}
	return string(r)
}

// OneTurn follows `un_tour`: one call of the stream and what it brings back.
// False if there was nothing to ask.
func (l *Deliverer) OneTurn() bool {
	if l.Suspended() {
		return false // suspended, the stream asks nothing any more
	}
	now := l.Clock()
	l.mu.Lock()
	l.Wakeup.Clear()
	var readyList []*Served
	var later []float64
	for _, s := range l.list() {
		if s.closed {
			continue
		}
		if s.nextTry <= now {
			readyList = append(readyList, s)
		} else {
			later = append(later, s.nextTry)
		}
	}
	l.mu.Unlock()
	if len(readyList) == 0 {
		return false
	}
	l.SendAcks()
	// What Agora had taken when this poll leaves: those receipts exist, it
	// will not serve them again; only the ones taken while the poll is in
	// flight stay aside from its page (pendingAck).
	l.mu.Lock()
	for _, s := range readyList {
		s.pollSeq = l.ackSeq
		clear(s.acked)
	}
	l.mu.Unlock()
	requests := make([]any, len(readyList))
	for i, s := range readyList {
		requests[i] = l.Request(s)
	}
	wait := PollWait(now, later)
	r, err := l.Call("POST", "/api/v3/connector/wait", pyjson.O("wait", wait, "sessions", requests),
		time.Duration(wait+20)*time.Second, 0)
	if err != nil {
		var rf *api.Refusal
		switch {
		case errors.As(err, &rf):
			kind := fmt.Sprintf("agora-%d", rf.Code)
			if rf.Code >= 500 {
				kind = "agora-http"
			}
			l.inOutage(kind, err.Error())
		default:
			l.inOutage("agora-down", err.Error())
		}
		return true
	}
	l.endOfOutage()
	ro := pyjson.Obj(r)
	for _, x := range pyjson.List(ro.Get("rejected")) {
		l.refused(pyjson.Obj(x))
	}
	for _, p := range pyjson.List(ro.Get("sessions")) {
		page := pyjson.Obj(p)
		sid, _ := pyjson.Int(page.Get("session_id"))
		l.mu.Lock()
		s := l.servedList[sid]
		l.mu.Unlock()
		if s != nil && !s.closed && !l.Suspended() {
			// the suspension fell during the long poll — the page is not
			// dropped off (no new turn starts), and nothing is lost: the
			// cursor does not advance, it will come back at resumption.
			l.Deposit(s, pyjson.List(page.Get("items")))
		}
	}
	l.SendAcks()
	return true
}

// PollWait: the long poll of the stream, cut short to the next retry of a
// session left out of it (a refused deposit, a page awaiting its
// acknowledgement) — that session's retry, and the messages that came for it
// meanwhile, would otherwise wait for the end of a poll that does not ask for
// it (agora#23). Whole seconds, at least 1, at most WaitS.
func PollWait(now float64, later []float64) int {
	wait := WaitS
	for _, t := range later {
		if w := int(math.Ceil(t - now)); w < wait {
			wait = max(w, 1)
		}
	}
	return wait
}

func (l *Deliverer) refused(x *pyjson.Object) {
	sid, _ := pyjson.Int(x.Get("session_id"))
	l.mu.Lock()
	s := l.servedList[sid]
	l.mu.Unlock()
	if s == nil {
		return
	}
	code := pyjson.Str(x.Get("code"))
	if code == "invalid_cursor" {
		s.After = ""
		return
	}
	// Closed, from another machine, unknown, or claimed by its relay: the
	// connector lets it go, without detaching it.
	l.shut(s, fmt.Sprintf("refused by Agora: %s (%s)", code, pyjson.Str(x.Get("cause"))), false)
}

func (l *Deliverer) inOutage(kind, detail string) {
	now := l.Clock()
	if l.outage == nil {
		l.outage = &outage{kind, now}
		l.journal(fmt.Sprintf("stream: error (%s): %s", kind, detail))
	}
	duration := now - l.outage.start
	if duration >= l.QuietOutageS {
		l.mu.Lock()
		var servedList []*Served
		for _, s := range l.list() {
			if !s.closed && !s.outageNotice {
				servedList = append(servedList, s)
			}
		}
		l.mu.Unlock()
		if len([]rune(detail)) > 300 {
			detail = string([]rune(detail)[:300])
		}
		for _, s := range servedList {
			s.outageNotice = true
			l.say(s, AnnounceOutage(kind, detail, duration))
		}
	}
	l.Stop.Wait(time.Duration(l.backoff * float64(time.Second)))
	l.backoff = min(l.backoff*2, MaxBackoffS)
}

func (l *Deliverer) endOfOutage() {
	l.backoff = 1
	if l.outage == nil {
		return
	}
	p := *l.outage
	duration := int64(l.Clock() - p.start)
	l.outage = nil
	l.mu.Lock()
	var saidList []*Served
	for _, s := range l.list() {
		if !s.closed && s.outageNotice {
			saidList = append(saidList, s)
		}
	}
	l.mu.Unlock()
	for _, s := range saidList {
		s.outageNotice = false
		l.say(s, fmt.Sprintf("restored (%s) after %d s.", p.kind, duration))
	}
	end := ""
	if len(saidList) == 0 {
		end = " (brief outage: sessions were not notified)"
	}
	l.journal(fmt.Sprintf("stream: restored (%s) after %d s%s", p.kind, duration, end))
}

// StreamLoop follows `boucle_flux`.
func (l *Deliverer) StreamLoop() {
	for !l.Stop.Is() {
		func() {
			defer func() {
				if r := recover(); r != nil { // the stream never dies silently
					l.journal(fmt.Sprintf("stream: error %T; retrying", r))
					l.Stop.Wait(time.Second)
				}
			}()
			if l.Suspended() {
				// nothing leaves while delivery is suspended (neither
				// drop-off, nor resumption); lifting it sets the wake-up,
				// pushed back from here.
				l.Wakeup.Clear()
				l.Wakeup.Wait(time.Second)
				return
			}
			l.mu.Lock()
			toResume := len(l.toResume) > 0 && l.Clock()-l.resumedAt >= RetakeS
			l.mu.Unlock()
			if toResume {
				l.ResumePending()
			}
			if !l.OneTurn() {
				l.mu.Lock()
				waiting := maxStreamWait
				first := true
				for _, s := range l.list() {
					if s.closed {
						continue
					}
					if first || s.nextTry < waiting {
						waiting, first = s.nextTry, false
					}
				}
				if !first {
					waiting = max(0.2, waiting-l.Clock())
				}
				if len(l.toResume) > 0 {
					waiting = min(waiting, RetakeS)
				}
				l.mu.Unlock()
				l.Wakeup.Wait(time.Duration(min(waiting, maxStreamWait) * float64(time.Second)))
			}
		}()
	}
}
