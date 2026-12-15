// Sessions (PUT /api/v3/connector/sessions/metrics): the round of sessions, one
// registry opened per served tool for the whole round, and the measurement
// of each session.
package connector

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

type turnContext struct {
	// registries: the contract.OpenableRegistry snapshot of each tool that
	// provides it, opened once for the whole round (key: ShortName()).
	registries map[string]contract.Registry
	keptList   map[string]map[string]bool
}

// openRegistries: the registry of each served tool that holds one (it
// replaces the former type assertion on the Claude Code adapter, the only
// one to hold one so far). Key: Name() (`agent_type`), like
// `ref["agent_type"]` and turnContext.gardees.
func openRegistries(tools []contract.Tool, servedTools []string) map[string]contract.Registry {
	out := map[string]contract.Registry{}
	for _, o := range tools {
		if !contract.Contains(servedTools, o.Name()) {
			continue
		}
		if ro, ok := o.(contract.OpenableRegistry); ok {
			out[o.Name()] = ro.OpenRegistry()
		}
	}
	return out
}

// Item follows `element`: nil for a tool the connector does not serve.
func (c *Connector) Item(ref contract.SessionRef, ctx *turnContext) *Item {
	name := ref.AgentType
	o := c.tool(name)
	if o == nil || !contract.Contains(c.ServedTools(), name) {
		return nil
	}
	var s *contract.LocalSession
	var no *contract.No
	func() {
		defer func() {
			if r := recover(); r != nil {
				s, no = nil, &contract.No{Reason: fmt.Sprintf("unreadable session (%T)", r)}
			}
		}()
		if ro, ok := o.(contract.OpenableRegistry); ok {
			s, no = ro.LocalSessionWithRegistry(ref, ctx.registries[name])
		} else {
			s, no = o.LocalSession(ref)
		}
	}()
	var states map[string]contract.State
	if no != nil {
		states = contract.CapabilitiesOf(o, contract.LevelTool, contract.ScopeSession, *no)
	} else {
		states = contract.CapabilitiesOf(o, contract.LevelTool, contract.ScopeSession, s)
	}
	var sid any
	if ref.SessionID != nil {
		sid = *ref.SessionID
	}
	m := &Metrics{}
	var act *SessionActivity
	if s != nil {
		if ctx.keptList[name] == nil {
			ctx.keptList[name] = map[string]bool{}
		}
		withPID := false
		if cc, ok := o.(contract.CompositeKey); ok {
			withPID = cc.KeyWithPID()
		}
		ctx.keptList[name][contract.KeptKey(s, withPID)] = true
		if err := measure(o, s, states, m); err != nil {
			sidTxt := "None"
			if ref.SessionID != nil {
				sidTxt = pyjson.Str(*ref.SessionID)
			}
			c.Journal(fmt.Sprintf("failed to measure session %s (%s)", sidTxt, err))
		}
		var err error
		if act, err = readActivity(o, s, states, sid); err != nil {
			c.Journal(fmt.Sprintf("unreadable activity for session %s (%s)", pyjson.Str(sid), err))
		}
	}
	p, a, mk := ToOrderedDeclarationWithKinds(states)
	v := ""
	if s != nil {
		v = s.Version
	}
	return &Item{SessionID: sid, Tool: name, Version: v, Present: p, Missing: a, MissingKinds: mk, Metrics: m, Activity: act}
}

func yes(states map[string]contract.State, id string) bool {
	_, ok := states[id].(contract.Yes)
	return ok
}

func measure(o contract.Tool, s *contract.LocalSession, states map[string]contract.State, m *Metrics) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%T", r)
		}
	}()
	if yes(states, CapContext) {
		cx, err := o.(contract.ReadsContext).ReadContext(s)
		if err != nil {
			// the failure leaves with the measurement — the local log keeps
			// its line, and Odea sees why the gauge is missing.
			e, r := contract.FailureState, BoundReason(err.Error())
			m.State, m.Reason = &e, &r
			return err
		}
		if cx != nil {
			u := cx.Used
			m.ContextUsed = &u
			if cx.Max != 0 {
				mx := cx.Max
				m.ContextMax = &mx
			}
			// the date of the value leaves with it.
			if cx.At != "" {
				du := cx.At
				m.MeasuredAt = &du
			}
			// the nature of the value, and the failure said by the adapter
			// (the read failed on its side, without error).
			if cx.Nature != "" {
				n := cx.Nature
				m.Nature = &n
			}
			if cx.State == contract.FailureState {
				e, r := contract.FailureState, BoundReason(cx.Reason)
				m.State, m.Reason = &e, &r
			}
		}
	}
	if yes(states, CapModel) {
		md, err := o.(contract.ReadsModel).ReadModel(s)
		if err != nil {
			return err
		}
		if md != "" {
			m.Model = &md
		}
		// the reasoning level, with the model (a tool that reads it; no
		// extra capability: it only makes sense with it).
		if lr, ok := o.(contract.ReadsReasoning); ok {
			if n := lr.ReadReasoning(s); n != "" {
				m.Reasoning = &n
			}
		}
	}
	if yes(states, CapTurn) {
		t, known, err := o.(contract.ReadsTurnState).ReadTurnState(s)
		if err != nil {
			return err
		}
		if known {
			m.InTurn = &t
		}
	}
	return nil
}

type sentOk struct {
	el   *Item
	when time.Time
}

// Sent: the elements already sent, per session (the state of the sessions
// loop).
type Sent = map[string]sentOk

// SessionsRound follows `tour_de_sessions`.
func (c *Connector) SessionsRound(sessions []*pyjson.Object, sentOnes map[string]sentOk) error {
	ctx := &turnContext{keptList: map[string]map[string]bool{}, registries: openRegistries(c.Tools, c.ServedTools())}
	now := time.Now()
	var batch []*Item
	var activities []*SessionActivity
	opened := map[string]bool{}
	for _, ref := range sessions {
		r := refOf(ref)
		el := c.Item(r, ctx)
		if el == nil {
			continue
		}
		k := pyjson.Str(ref.Get("session_id"))
		opened[pyjson.Str(el.SessionID)] = true
		if el.Activity != nil {
			activities = append(activities, el.Activity)
		}
		var since float64
		var before *Item
		if e, ok := sentOnes[k]; ok {
			before, since = e.el, now.Sub(e.when).Seconds()
		} else {
			since = float64(now.UnixNano()) / 1e9 // `time.monotonic() - 0.0`
		}
		if ToRepeat(before, el, since) {
			batch = append(batch, el)
		}
	}
	for _, o := range c.Tools {
		if ob, ok := o.(contract.Forgetter); ok {
			g := ctx.keptList[o.Name()]
			if g == nil {
				g = map[string]bool{}
			}
			ob.Forget(g)
		}
	}
	if err := c.sendMetrics(batch, sentOnes, now); err != nil {
		return err
	}
	return c.sendActivities(activities, opened, now)
}

// sendMetrics: the batch of elements worth saying again.
func (c *Connector) sendMetrics(batch []*Item, sentOnes map[string]sentOk, now time.Time) error {
	if len(batch) == 0 {
		return nil
	}
	views := make([]any, len(batch))
	for i, el := range batch {
		views[i] = el.View()
	}
	r, err := c.call("PUT", "/api/v3/connector/sessions/metrics", pyjson.O("sessions", views))
	if err != nil {
		return err
	}
	refusal := map[string]*pyjson.Object{}
	for _, x := range pyjson.List(pyjson.Obj(r).Get("sessions")) {
		xo := pyjson.Obj(x)
		if xo != nil && !pyjson.Truthy(xo.Get("taken")) {
			refusal[pyjson.Str(xo.Get("session_id"))] = xo
		}
	}
	for _, el := range batch {
		k := pyjson.Str(el.SessionID)
		if x, ok := refusal[k]; ok {
			c.Journal(fmt.Sprintf("session %s refused: %s (%s)", k, pyjson.Str(x.Get("code")), pyjson.Str(x.Get("reason"))))
			delete(sentOnes, k)
		} else {
			sentOnes[k] = sentOk{el, now}
		}
	}
	return nil
}

func refOf(o *pyjson.Object) contract.SessionRef {
	key, _ := o.Get("session_key").(string)
	name, _ := o.Get("agent_type").(string)
	ref := contract.SessionRef{SessionKey: key, AgentType: name}
	if n, ok := pyjson.Int(o.Get("session_id")); ok {
		ref.SessionID = &n
	}
	if n, ok := pyjson.IntValue(o.Get("pid")); ok {
		p := n
		ref.PID = &p
	}
	return ref
}

// ReadSessions follows `lire_sessions`.
func (c *Connector) ReadSessions() ([]*pyjson.Object, error) {
	r, err := c.call("GET", "/api/v3/connector/sessions", nil)
	if err != nil {
		return nil, err
	}
	var out []*pyjson.Object
	for _, x := range pyjson.List(pyjson.Obj(r).Get("sessions")) {
		if o := pyjson.Obj(x); o != nil && o.Has("session_id") {
			out = append(out, o)
		}
	}
	return out, nil
}
