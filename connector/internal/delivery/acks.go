// The acknowledgements: the inputs already dropped off, and their real
// reading.
package delivery

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// -- acknowledge ----------------------------------------------------------

// SendAcks follows `envoyer_accuses`: the pending acknowledgements, in
// one batch.
func (l *Deliverer) SendAcks() {
	l.acksM.Lock()
	defer l.acksM.Unlock()
	l.mu.Lock()
	type acc struct {
		sid  int64
		upTo string
		ids  []string
	}
	var batch []acc
	for _, s := range l.list() {
		if s.toAck != "" {
			a := acc{sid: s.SessionID, upTo: s.toAck}
			for id := range s.acking {
				a.ids = append(a.ids, id)
			}
			batch = append(batch, a)
		}
	}
	l.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	body := make([]any, len(batch))
	bySid := map[int64]string{}
	idsOf := map[int64][]string{}
	for i, a := range batch {
		body[i] = pyjson.O("session_id", a.sid, "up_to", a.upTo)
		bySid[a.sid] = a.upTo
		idsOf[a.sid] = a.ids
	}
	r, err := l.Call("POST", "/api/v3/connector/acks", pyjson.O("acks", body), 15*time.Second, 0)
	if err != nil {
		l.journal(fmt.Sprintf("acks deferred (%s)", err))
		return
	}
	for _, x := range pyjson.List(pyjson.Obj(r).Get("acks")) {
		xo := pyjson.Obj(x)
		sid, _ := pyjson.Int(xo.Get("session_id"))
		if !pyjson.Truthy(xo.Get("taken")) {
			l.journal(fmt.Sprintf("ack refused for session %s: %s (%s)", pyjson.Str(xo.Get("session_id")),
				pyjson.Str(xo.Get("code")), pyjson.Str(xo.Get("cause"))))
		}
		taken := pyjson.Truthy(xo.Get("taken"))
		l.mu.Lock()
		if s := l.servedList[sid]; s != nil {
			if s.toAck == bySid[sid] {
				s.toAck = ""
			}
			// answered: a refused one may be served again and must go; a
			// taken one stays aside from the pages of the polls that left
			// before this answer (pendingAck).
			if taken && len(idsOf[sid]) > 0 {
				l.ackSeq++
				if s.acked == nil {
					s.acked = map[string]int64{}
				}
			}
			for _, id := range idsOf[sid] {
				delete(s.acking, id)
				if taken {
					s.acked[id] = l.ackSeq
				}
			}
		}
		l.mu.Unlock()
	}
}

// CollectEntries follows `releve_entrees`: the messages that ACTUALLY entered
// are acknowledged. True if there are any.
func (l *Deliverer) CollectEntries() bool {
	seenSet := false
	l.mu.Lock()
	var servedList []*Served
	for _, s := range l.list() {
		if _, ack, _ := contract.Properties(l.Tools[s.Tool]); !s.closed && ack {
			servedList = append(servedList, s)
		}
	}
	l.mu.Unlock()
	for _, s := range servedList {
		e, ok := s.Delivery.(contract.Entered)
		if !ok {
			continue
		}
		entered := e.Entered()
		if len(entered) == 0 {
			continue
		}
		l.mu.Lock()
		var handedOver []int64
		for _, id := range entered {
			if c, ok := s.entries[id]; ok {
				delete(s.entries, id)
				if c != "" {
					s.toAck = Further(s.toAck, c)
					if s.acking == nil {
						s.acking = map[string]bool{}
					}
					s.acking[id] = true
					seenSet = true
				}
			}
			if line := s.enters(id); line != 0 { // ✅
				handedOver = append(handedOver, line)
			}
		}
		l.mu.Unlock()
		l.redeliver(s, handedOver)
		l.journal(fmt.Sprintf("picked up by session %d: %d message(s)", s.SessionID, len(entered)))
	}
	if seenSet {
		l.reportActivity(false)
	}
	return seenSet
}
