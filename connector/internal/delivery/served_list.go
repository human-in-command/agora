// The served sessions: their ordered table, their handover (the hook shim),
// and their end (fermer, Drop, Shutdown), plus the life of the loop (pulse,
// start).
package delivery

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// -- the served sessions ---------------------------------------------------

// Served: a session the connector delivers to.
type Served struct {
	SessionID   int64
	Tool        string
	Key         string
	Signal      contract.Signal // what the hook shim said (token included): never logged
	Session     *contract.LocalSession
	Delivery    contract.Delivery
	After       string // cursor of what is already dropped off ("": None)
	seenThreads map[string]bool
	toAck       string
	entries     map[string]string // id → cursor (acknowledged at entry)
	// acking: the ids whose entry was read (CollectEntries) and whose
	// acknowledgement Agora has not confirmed yet — Agora serves them again
	// until then, and they must not be written a second time (agora#23).
	acking map[string]bool
	// acked: the ids whose acknowledgement Agora took, with the ackSeq of
	// that answer; pollSeq: the ackSeq when the stream's last poll for this
	// session left. A page of a poll that left before the acknowledgement
	// was taken may still carry the message (agora#23): it is not written
	// again.
	acked        map[string]int64
	pollSeq      int64
	failingSince float64
	failingNow   bool
	backoff      float64
	nextTry      float64
	outageNotice bool
	closed       bool
	// the awaited inputs, with their thread and the time of the drop-off,
	// and the ⏳ lines of the session (waiting.go).
	depositedList map[string]deposited
	waiting       *turnWait
}

// Deliverer: the connector's delivery: the served sessions, the stream, the
// acknowledgements, the life of the sessions.
type Deliverer struct {
	Call         Call
	Tools        map[string]contract.Tool
	Machine      contract.Machine
	ToolState    func(string) string
	Journal      func(string)
	File         string // "": no state on the machine
	KeepTokens   bool
	QuietOutageS float64
	Clock        func() float64
	// WatchUp: does the idle watch of a session hold its connection to
	// the service (ZCode, `agora attendre`)? It then counts as "listening".
	WatchUp func(tool, key string) bool
	// OnActivity: notifies SessionsLoop of a handover (`rereadList`
	// true) or of a delivery / entry of a message (`rereadList` false).
	OnActivity func(rereadList bool)

	mu         sync.Mutex
	acksM      sync.Mutex
	servedList map[int64]*Served
	order      []int64
	Wakeup     *Event
	Stop       *Event
	outage     *outage
	backoff    float64
	// the sessions to be resumed (Agora unreachable at restart), not yet
	// validated (ReadSignal does it at each try)
	toResume  []map[string]any
	resumedAt float64
	// suspended: delivery is suspended (the drain of a redeployment) — see
	// suspension.go.
	suspended bool
	// ackSeq: counts the acknowledgements Agora took (Served.acked).
	ackSeq int64
}

type outage struct {
	kind  string
	start float64
}

// NewDeliverer: with the Python's defaults.
func NewDeliverer(call Call, tools []contract.Tool, m contract.Machine) *Deliverer {
	l := &Deliverer{Call: call, Tools: map[string]contract.Tool{}, Machine: m,
		QuietOutageS: QuietOutageS, servedList: map[int64]*Served{}, Wakeup: NewEvent(),
		Stop: NewEvent(), backoff: 1}
	for _, o := range tools {
		l.Tools[o.Name()] = o
	}
	start := time.Now()
	l.Clock = func() float64 { return time.Since(start).Seconds() }
	return l
}

func (l *Deliverer) journal(m string) {
	if l.Journal != nil {
		l.Journal(m)
	}
}

func (l *Deliverer) reportActivity(rereadList bool) {
	if l.OnActivity != nil {
		l.OnActivity(rereadList)
	}
}

func (l *Deliverer) toolState(name string) string {
	if l.ToolState == nil {
		return ""
	}
	return l.ToolState(name)
}

// -- ordered table (the order of a Python dict) --

func (l *Deliverer) put(s *Served) {
	if _, ok := l.servedList[s.SessionID]; !ok {
		l.order = append(l.order, s.SessionID)
	}
	l.servedList[s.SessionID] = s
}

func (l *Deliverer) remove(sid int64) {
	if _, ok := l.servedList[sid]; !ok {
		return
	}
	delete(l.servedList, sid)
	for i, x := range l.order {
		if x == sid {
			l.order = append(l.order[:i:i], l.order[i+1:]...)
			break
		}
	}
}

func (l *Deliverer) list() []*Served {
	out := make([]*Served, 0, len(l.order))
	for _, sid := range l.order {
		out = append(out, l.servedList[sid])
	}
	return out
}

// Served: the served session of this number (nil otherwise).
func (l *Deliverer) ServedOf(sid int64) *Served {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.servedList[sid]
	if s == nil || s.closed {
		return nil
	}
	return s
}

// ServedByKey: the served session of this tool and this key (nil
// otherwise).
func (l *Deliverer) ServedByKey(tool, key string) *Served {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.list() {
		if s.Tool == tool && s.Key == key && !s.closed {
			return s
		}
	}
	return nil
}

// -- hand over a session (the hook shim) ----------------------------------

func manyPerProcess(o contract.Tool) bool {
	p, ok := o.(contract.MultipleSessionsPerProcess)
	return ok && p.MultipleSessionsPerProcess()
}

func open(delivered contract.Delivers, s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	liv, err := delivered.OpenDelivery(s, sig)
	if err == nil {
		return liv, nil
	}
	// a dedicated sentinel (contract.AlreadyDeliveredRefusal), no more substring
	// comparison on the refusal message; it belongs to the contract.Refusal
	// family (errors.Is spots it, errors.As returns the reason).
	var r *contract.Refusal
	if errors.As(err, &r) {
		if errors.Is(err, contract.AlreadyDeliveredRefusal) {
			return nil, refusal("deja_livree", r.Reason)
		}
		return nil, refusal("livraison_refusee", r.Reason)
	}
	if contract.IsNotSupported(err) {
		return nil, refusal("livraison_non_portee", err.Error())
	}
	return nil, refusal("livraison_refusee", err.Error())
}

func localSession(o contract.Tool, ref contract.SessionRef) (s *contract.LocalSession, no *contract.No, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = refusal("session_introuvable", fmt.Sprintf("unreadable session (%T)", r))
		}
	}()
	s, no = o.LocalSession(ref)
	return s, no, nil
}

// ServeSignal: delivery of an already built signal (from ReadSignal), for a
// tool that composes its own welcome (contract.CustomWelcome) without
// going through Welcome.Deliver (which imposes the rules of Claude Code:
// wake_mode, messaging socket…).
func (l *Deliverer) ServeSignal(sig contract.Signal, peerPID int, aPID bool, resumed bool) (string, error) {
	return l.serve(sig, peerPID, aPID, resumed)
}

// serve follows `_servir`.
func (l *Deliverer) serve(sig contract.Signal, peerPID int, aPID bool, resumed bool) (string, error) {
	name := sig.Tool
	tool := l.Tools[name]
	if tool == nil {
		return "", refusal("outil_inconnu", "the connector does not know tool "+name)
	}
	if l.toolState(name) == "exclu" {
		return "", refusal("outil_exclu", name+" is excluded by the owner on this machine (Machines view of Agora): its sessions are not served")
	}
	delivered, ok := tool.(contract.Delivers)
	if !ok {
		return "", refusal("livraison_non_portee", "the connector cannot deliver to "+name)
	}
	pid, withPID := pidOf(sig)
	if !resumed {
		pair := peerPID
		if !aPID {
			pair = 0
		}
		if err := local.VerifyAncestry(name, pid, withPID, pair, l.Machine); err != nil {
			return "", err
		}
	}
	sid := sig.SessionID
	key := sig.Key
	ref := contract.SessionRef{SessionID: &sid, SessionKey: key, AgentType: name}
	if withPID {
		p := pid
		ref.PID = &p
	}
	session, no, err := localSession(tool, ref)
	if err != nil {
		return "", err
	}
	if no != nil {
		return "", refusal("session_introuvable", no.Reason)
	}
	l.mu.Lock()
	var already *Served
	var replacedList []*Served
	for _, s := range l.list() {
		if s.Tool == name && s.Key == key && !s.closed {
			already = s
			break
		}
	}
	if withPID && !manyPerProcess(tool) {
		for _, s := range l.list() {
			if s != already && s.Tool == name && !s.closed {
				if p, ok := pidOf(s.Signal); ok && p == pid {
					replacedList = append(replacedList, s)
				}
			}
		}
	}
	l.mu.Unlock()
	for _, s := range replacedList {
		// The same conversation of the tool (same process) under another
		// key: /clear, a new conversation. Only one is served (an audit
		// finding).
		l.shut(s, fmt.Sprintf("replaced by session %d (same process %d)", sid, pid), false)
	}
	var liv contract.Delivery
	fresh := false
	if already != nil {
		already.Delivery.Refresh(sig)
		liv = already.Delivery
	} else {
		liv, err = open(delivered, session, sig)
		if err != nil {
			return "", err
		}
		fresh = true
	}
	r, err := l.Call("POST", fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", sid),
		pyjson.O("deliverer", "connector"), 5*time.Second, 0)
	if err != nil {
		if !isAgora(err) {
			return "", err
		}
		if fresh {
			_ = liv.Close()
		} else if already != nil {
			l.shut(already, "claim refused", false)
		}
		return "", refusal(agoraCode(err), "Agora did not hand the session over to the connector ("+err.Error()+")")
	}
	l.mu.Lock()
	if already != nil && already.closed {
		// Closed during the claim (the pulse of the old process said it
		// dead): its lock is released, we take it back.
		n, err := open(delivered, session, sig)
		if err != nil {
			l.mu.Unlock()
			return "", err
		}
		liv, already = n, nil
	}
	if already != nil {
		if already.SessionID != sid {
			l.remove(already.SessionID)
			already.SessionID, already.After = sid, ""
		}
		already.Signal, already.Session = sig, session
		l.put(already)
	} else {
		l.put(&Served{SessionID: sid, Tool: name, Key: key, Signal: sig, Session: session, Delivery: liv,
			seenThreads: map[string]bool{}, entries: map[string]string{}, backoff: 1})
	}
	l.mu.Unlock()
	l.Persist()
	l.Wakeup.Set()
	l.reportActivity(true)
	what := "served"
	if resumed {
		what = "resumed"
	}
	end := ""
	if !pyjson.Equal(pyjson.Obj(r).Get("deliverer"), "connector") {
		end = " (Agora response without deliverer)"
	}
	l.journal(fmt.Sprintf("session %d (%s) %s by connector%s", sid, name, what, end))
	p := liv.Detail()
	if p == "" {
		p = "by the machine connector"
	}
	return "delivered " + p, nil
}

// -- close -----------------------------------------------------------------

// detachReason: the reason of the detachment, said by Agora in the
// threads the session leaves — one line, 200 characters at most (the
// server's bound).
func detachReason(why string) string {
	m := []rune(strings.Join(strings.Fields(why), " "))
	if len(m) > 200 {
		m = append(m[:199], '…')
	}
	return string(m)
}

func (l *Deliverer) shut(s *Served, why string, detach bool) {
	l.mu.Lock()
	if s.closed {
		l.mu.Unlock()
		return
	}
	s.closed = true
	if l.servedList[s.SessionID] == s {
		l.remove(s.SessionID)
	}
	l.mu.Unlock()
	if detach {
		_, err := l.Call("DELETE", fmt.Sprintf("/api/v3/sessions/%d", s.SessionID),
			pyjson.O("reason", detachReason(why)), 5*time.Second, s.SessionID)
		if err == nil {
			l.journal(fmt.Sprintf("session %d detached: %s", s.SessionID, why))
		} else {
			l.journal(fmt.Sprintf("failed to detach session %d (%s)", s.SessionID, err))
		}
	} else {
		l.journal(fmt.Sprintf("session %d plus servie : %s", s.SessionID, why))
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				l.journal(fmt.Sprintf("closing delivery %d: %T", s.SessionID, r))
			}
		}()
		if err := s.Delivery.Close(); err != nil {
			l.journal(fmt.Sprintf("closing delivery %d: %T", s.SessionID, err))
		}
	}()
	l.Persist()
}

// Drop: the session is no longer served (without detaching it); true if it
// was. Used by `agora off`.
func (l *Deliverer) Drop(sid int64, why string) bool {
	s := l.ServedOf(sid)
	if s == nil {
		return false
	}
	l.shut(s, why, false)
	return true
}

// DropByKey: like Drop, but by (tool, key) — what the connector knows
// of an `agora/session.terminate` action it has just reported
// (internal/connector.AfterTerminate, called right after the tool has
// terminated the conversation). Never a detachment here: reporting the
// action (POST /api/v3/connector/actions/{id}/result) already detaches the session
// on the server side (lancement.rendre); doing it here too raced that
// report, with "a quitté le fil" logged before "terminée". fermer() being
// idempotent (s.fermee), a pulse that would detect the same end in the
// meantime does not detach a second time either.
func (l *Deliverer) DropByKey(tool, key, why string) bool {
	s := l.ServedByKey(tool, key)
	if s == nil {
		return false
	}
	return l.Drop(s.SessionID, why)
}

// Shutdown follows `arreter`: releases the locks; the state remains, for
// resumption.
func (l *Deliverer) Shutdown() {
	l.Stop.Set()
	l.Wakeup.Set()
	l.mu.Lock()
	servedList := l.list()
	l.mu.Unlock()
	for _, s := range servedList {
		func() {
			defer func() {
				if r := recover(); r != nil {
					l.journal(fmt.Sprintf("Close() of %s: recovered panic (%v)", s.Key, r))
				}
			}()
			_ = s.Delivery.Close()
		}()
	}
}

// -- the life of the sessions ----------------------------------------------

// OnePulse follows `un_pouls`.
func (l *Deliverer) OnePulse() {
	l.mu.Lock()
	var servedList []*Served
	for _, s := range l.list() {
		if !s.closed {
			servedList = append(servedList, s)
		}
	}
	l.mu.Unlock()
	for _, s := range servedList {
		if l.toolState(s.Tool) == "exclu" {
			l.resumeLater(s)
			l.shut(s, "tool excluded by owner (Machines view)", false)
			continue
		}
		var alive, endDecided bool
		var why string
		read := func() (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					l.journal(fmt.Sprintf("unreadable pulse for session %d (%T)", s.SessionID, r))
					ok = false
				}
			}()
			alive, why, endDecided = s.Delivery.Pulse()
			return true
		}()
		if read && !alive {
			// a termination already decided by an action being reported
			// (AfterTerminate/DropByKey) is not detached here — reporting
			// the action does it on the server side; only a death observed
			// on its own is.
			l.shut(s, why, !endDecided)
		}
	}
}

func (l *Deliverer) loop(period float64, name string, f func()) {
	for !l.Stop.Wait(time.Duration(period * float64(time.Second))) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					l.journal(fmt.Sprintf("%s: error %T", name, r))
				}
			}()
			f()
		}()
	}
}

// Start follows `demarrer`: the three loops (stream, life, inputs).
func (l *Deliverer) Start() *Deliverer {
	go l.StreamLoop()
	go l.loop(LifetimeS, "session lifetime", l.OnePulse)
	go l.loop(EntriesS, "entries", func() {
		if l.CollectEntries() {
			l.SendAcks()
		}
		l.AnnounceWaits()
	})
	return l
}
