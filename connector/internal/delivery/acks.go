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
	}
	var batch []acc
	for _, s := range l.list() {
		if s.toAck != "" {
			batch = append(batch, acc{s.SessionID, s.toAck})
		}
	}
	l.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	body := make([]any, len(batch))
	bySid := map[int64]string{}
	for i, a := range batch {
		body[i] = pyjson.O("session_id", a.sid, "up_to", a.upTo)
		bySid[a.sid] = a.upTo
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
		l.mu.Lock()
		if s := l.servedList[sid]; s != nil && s.toAck == bySid[sid] {
			s.toAck = ""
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
