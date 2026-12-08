// The "my session" operations: whoami, role, presence, pause, resume,
// welcome, context, capabilities, effort, handoff note.
package operations

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- my session --

func optText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func (g *Operations) self(_ A, _ *string) (Output, error) {
	i := g.ident
	at := i.AgentType
	if at == "" {
		at = "?"
	}
	var l string
	switch {
	case i.Handle != "" && i.Code != "":
		l = fmt.Sprintf("%s#%s (session #%d, %s)", i.Handle, i.Code, i.SessionID, at)
	case i.Handle != "":
		l = fmt.Sprintf("%s (session #%d, %s)", i.Handle, i.SessionID, at)
	default:
		l = fmt.Sprintf("session #%d", i.SessionID)
		if i.Code != "" {
			l += " \"" + i.Code + "\""
		}
		l += " (" + at + ")"
	}
	l += " — recognized by " + sourceWord(i.Source) + " (" + i.Detail + ")"
	// the share of context of the calling session, read at Agora's — the
	// identity never waits for it (timingMeasure bounds the call). The same
	// response carries its spawned sessions that are still alive.
	self, err := g.selfOf()
	m := pyjson.Obj(self.Get("metrics"))
	canMeasure := sessionCanMeasureContext(self)
	if err == nil && !contextMetricPresent(m) && g.localMetric != nil {
		localAllowed, mLocal := g.localMetric()
		if localAllowed {
			canMeasure = true
		}
		if mLocal != nil {
			m = mLocal
		}
	}
	launchedList := pyjson.List(self.Get("launched"))
	raw := pyjson.O("session_id", i.SessionID, "code", optText(i.Code),
		"agent_type", optText(i.AgentType), "source", i.Source, "detail", i.Detail)
	raw.Set("mesures", m)
	if self.Has("launched") { // an older server does not give it
		raw.Set("lancees", self.Get("launched"))
	}
	return Output{Text: l + "\n" + contextLineFor(m, err, canMeasure) + launchedLines(launchedList), Raw: raw}, nil
}

// sourceWord: how the session was recognized, as the identity line says
// it. The source keeps its internal name everywhere else.
func sourceWord(source string) string {
	if source == "ascendance" {
		return "ancestry"
	}
	return source
}

func contextMetricPresent(m *pyjson.Object) bool {
	if m == nil {
		return false
	}
	if pyjson.Equal(m.Get("state"), "failed") {
		return true
	}
	_, ok := pyjson.Int(m.Get("context_used"))
	return ok
}

func sessionCanMeasureContext(self *pyjson.Object) bool {
	if self == nil {
		return false
	}
	caps := pyjson.Obj(self.Get("capabilities"))
	if caps == nil {
		return false
	}
	c := pyjson.Obj(caps.Get("agora/session.context.read"))
	return c != nil && pyjson.Equal(c.Get("state"), "yes")
}

// launchedLines: the sessions this one (or the lineage it succeeds) spawned
// and that are still alive — action number, role, code, thread, since when,
// last activity; the command to terminate them. Nothing when there are none:
// `agora moi` stays short.
func launchedLines(launchedList []any) string {
	if len(launchedList) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nsessions spawned, still alive (%d) — to terminate when their lot is delivered"+
		": agora terminate --action <n>", len(launchedList))
	for _, v := range launchedList {
		o := pyjson.Obj(v)
		if o == nil {
			continue
		}
		l := "\n  #" + s(o.Get("action_id"))
		if r := o.Get("role"); r != nil {
			l += " \"" + OneLine(r, 60) + "\""
		}
		if c := o.Get("code"); pyjson.Truthy(c) {
			l += " (#" + s(c) + ")"
		}
		if f := pyjson.Obj(o.Get("thread")); f != nil {
			l += " · thread " + s(f.Get("id"))
		}
		if d, ok := pyjson.Int(o.Get("depuis_s")); ok {
			l += " · spawned " + ago(d)
		}
		if !pyjson.Truthy(o.Get("declared")) {
			l += " · not declared yet"
		} else if a, ok := pyjson.Int(o.Get("activite_s")); ok {
			l += " · active " + ago(a)
		}
		b.WriteString(l)
	}
	return b.String()
}

// ago: "just now", "12 min ago", "1 h 05 ago", "3 d ago" (beyond two
// days, hours no longer help).
func ago(sec int64) string {
	switch {
	case sec < 60:
		return "just now"
	case sec >= 48*3600:
		return fmt.Sprintf("%d d ago", sec/86400)
	}
	return HumanDuration(sec) + " ago"
}

// timingMeasure: the maximum wait for the share of context in `agora moi` —
// its identity line never waits for it (2-3 s at most). A variable for
// tests.
var timingMeasure = 2500 * time.Millisecond

// errMeasureTimeout: the measurement did not come in time (the call goes on in
// the background, its response is lost).
var errMeasureTimeout = errors.New("measurement not received in time")

// selfOf: what Agora knows of ITS session (GET /api/v3/sessions/{id}/capabilities,
// the route of `agora contexte`) — its `mesures` view, its `lancees` —
// without ever waiting more than timingMeasure. A nil object: Agora did not
// answer (err), or nothing to read.
func (g *Operations) selfOf() (*pyjson.Object, error) {
	type rep struct {
		m   *pyjson.Object
		err error
	}
	c := make(chan rep, 1)
	go func() {
		r, _, err := g.get(fmt.Sprintf("/api/v3/sessions/%d/capabilities", g.sid))
		if err != nil {
			c <- rep{err: err}
			return
		}
		c <- rep{m: r}
	}()
	select {
	case r := <-c:
		return r.m, r.err
	case <-time.After(timingMeasure):
		return nil, errMeasureTimeout
	}
}

// contextLine: the share of context of the calling session, in one line —
// "context: 43% (430 k / 1 M)", its age when the value is more than a few
// minutes old; without a measurement, "no measurement (the tool does not
// give it)". The contract held: a cumulative total is never compared to a
// window, a failure says its reason. `err`: Agora did not answer (or not in
// time) — said, never silent.
func contextLine(m *pyjson.Object, err error) string {
	return contextLineFor(m, err, false)
}

func contextLineFor(m *pyjson.Object, err error, canMeasure bool) string {
	if err != nil {
		return "context: unknown (Agora did not answer)"
	}
	withoutMetric := "context: no measurement (the tool does not give it)"
	if canMeasure {
		withoutMetric = "context: not measured yet (first reading pending)"
	}
	if m == nil {
		return withoutMetric
	}
	if pyjson.Equal(m.Get("state"), "failed") {
		return "context: measurement failed (" +
			OneLine(pyjson.Or(m.Get("reason"), "unknown reason"), 80) + ")" + metricAge(m)
	}
	u, ok := pyjson.Int(m.Get("context_used"))
	if !ok {
		return withoutMetric
	}
	var l string
	mx, mxOk := pyjson.Int(m.Get("context_max"))
	switch {
	case pyjson.Equal(m.Get("nature"), "cumulative"):
		l = "context: " + CompactSize(u) + " (cumulative)"
	case m.Get("percent") != nil:
		l = "context: " + percent(m.Get("percent")) + "%"
		if mxOk {
			l += " (" + CompactSize(u) + " / " + CompactSize(mx) + ")"
		}
	case mxOk:
		l = "context: " + CompactSize(u) + " / " + CompactSize(mx)
	default:
		l = "context: " + CompactSize(u) + " (window unknown)"
	}
	return l + metricAge(m)
}

// metricAge: the age of the value when it is more than a few minutes old —
// "· measured 12 min ago"; a fresh value does not say it.
func metricAge(m *pyjson.Object) string {
	a, ok := pyjson.Int(m.Get("age_s"))
	if !ok || a < 300 {
		return ""
	}
	return " · measured " + HumanDuration(a) + " ago"
}

// percent: a served percentage, rounded (61.7 → 62; the server already
// rounds, this does not mislead on an old server).
func percent(v any) string {
	if n, ok := pyjson.Number(v); ok {
		return fmt.Sprintf("%.0f", n)
	}
	return s(v)
}

func (g *Operations) settle(body *pyjson.Object) (*pyjson.Object, any, error) {
	return g.sending("PATCH", fmt.Sprintf("/api/v3/sessions/%d", g.sid), body)
}

func (g *Operations) role(a A, _ *string) (Output, error) {
	if a.b("clear") == a.b("role") {
		return Output{}, usage("give a role, or --clear", `agora role "<role>"`)
	}
	var v any = a.v("role")
	if a.b("clear") {
		v = nil
	}
	r, raw, err := g.settle(pyjson.O("role", v))
	if err != nil {
		return Output{}, err
	}
	if a.b("clear") {
		return Output{Text: "ok role cleared", Raw: raw}, nil
	}
	return Output{Text: "ok role \"" + s(pyjson.Or(r.Get("role"), a.v("role"))) + "\"", Raw: raw}, nil
}

func (g *Operations) presence(a A, _ *string) (Output, error) {
	if a.s("state") == "clear" {
		if a.b("note") {
			return Output{}, usage("--note with clear", "agora presence clear")
		}
		_, raw, err := g.settle(pyjson.O("presence", nil))
		if err != nil {
			return Output{}, err
		}
		return Output{Text: "ok presence cleared", Raw: raw}, nil
	}
	body := pyjson.O("presence", words.Wire(words.Presence, a.v("state")))
	if a.b("note") {
		body.Set("presence_note", a.v("note"))
	}
	_, raw, err := g.settle(body)
	if err != nil {
		return Output{}, err
	}
	t := "ok presence: " + s(words.Wire(words.Presence, a.v("state")))
	if a.b("note") {
		t += " (" + a.s("note") + ")"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) pause(_ A, _ *string) (Output, error) {
	_, raw, err := g.settle(pyjson.O("push_paused", true))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok push suspended (agora resume lifts it; so does the next start " +
		"of the conversation)", Raw: raw}, nil
}

func (g *Operations) resume(_ A, _ *string) (Output, error) {
	_, raw, err := g.settle(pyjson.O("push_paused", false))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok push resumed", Raw: raw}, nil
}

func (g *Operations) sheet(a A, _ *string) (Output, error) {
	if a.b("served") {
		if a.b("full") {
			return Output{}, usage("--served and --full exclude each other",
				"agora welcome --served  or  agora welcome --full")
		}
		return g.servedSheet()
	}
	var short any = "true"
	if a.b("full") {
		short = nil
	}
	r, raw, err := g.get(fmt.Sprintf("/api/v3/sessions/%d/welcome", g.sid) +
		Q(Param{"format", "json"}, Param{"access", words.Wire(words.Welcome, "commande")}, Param{"short", short}))
	if err != nil {
		return Output{}, err
	}
	text := strings.TrimRight(s(pyjson.Or(r.Get("text"), "")), "\n")
	// the wake-up line comes from the connector, which knows whether it
	// delivers to the session (the server no longer says it) — added like
	// the hook.
	if g.wakeupLines != nil {
		if l := g.wakeupLines(); len(l) > 0 {
			text += "\n" + strings.Join(l, "\n")
		}
	}
	return Output{Text: text, Raw: raw}, nil
}

// servedSheet: the welcome sheet as the tool received it, byte for byte (the
// text the connector served and pushed to Agora), then a line: when, by
// which tool, its size against the tool's cap.
func (g *Operations) servedSheet() (Output, error) {
	r, raw, err := g.get(fmt.Sprintf("/api/v3/sessions/%d/served-welcome", g.sid))
	if err != nil {
		return Output{}, err
	}
	ceiling := "cap unknown"
	if p, ok := pyjson.Int(r.Get("max_characters")); ok && p > 0 {
		ceiling = fmt.Sprintf("cap %d", p)
	}
	line := fmt.Sprintf("served at %s by %s: %s char. / %s", HM(r.Get("served_at")), s(r.Get("tool")),
		s(r.Get("characters")), ceiling)
	if pyjson.Truthy(r.Get("short")) {
		line += " — short sheet, for lack of room (agora welcome --full)"
	}
	return Output{Text: s(pyjson.Or(r.Get("body"), "")) + "\n" + line, Raw: raw}, nil
}

func (g *Operations) context(_ A, _ *string) (Output, error) {
	r, raw, err := g.get(fmt.Sprintf("/api/v3/sessions/%d/capabilities", g.sid))
	if err != nil {
		return Output{}, err
	}
	// under the measurement, what the session knows about itself besides —
	// its tokens and its account's quota. An older server does not serve
	// `effort`: nothing is said about it.
	lines := []string{metricLine(pyjson.Obj(r.Get("metrics")), pyjson.Obj(r.Get("effort")),
		r.Has("effort"))}
	for _, l := range []string{tokensLine(pyjson.Obj(r.Get("usage"))),
		quotaLine(pyjson.Obj(r.Get("quota")))} {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return Output{Text: strings.Join(lines, "\n"), Raw: raw}, nil
}

// effortLine: the level served or requested at spawn; without it, the
// tool's default (which Agora does not know).
func effortLine(e *pyjson.Object) string {
	if e == nil {
		return "effort: the tool's default"
	}
	if e.Get("source") == "launch" {
		return "effort " + s(e.Get("level")) + " (asked at spawn)"
	}
	return "effort " + s(e.Get("level"))
}

// metricLine: model, effort, context, turn, age of the measurement.
func metricLine(m, effort *pyjson.Object, said bool) string {
	e := ""
	if said {
		e = effortLine(effort)
	}
	if m == nil {
		l := "no measurement for this session (the connector has not measured it yet)"
		if e != "" {
			l += " · " + e
		}
		return l
	}
	bits := []string{s(pyjson.Or(m.Get("model"), "unknown model")), e}
	if m.Get("context_used") != nil {
		c := "context " + pyjson.Thousands(m.Get("context_used"))
		if pyjson.Truthy(m.Get("context_max")) {
			c += " / " + pyjson.Thousands(m.Get("context_max"))
		}
		if m.Get("percent") != nil {
			c += " (" + s(m.Get("percent")) + "%)"
		}
		bits = append(bits, c)
	}
	if m.Get("in_turn") != nil {
		if pyjson.Truthy(m.Get("in_turn")) {
			bits = append(bits, "in a turn")
		} else {
			bits = append(bits, "at rest")
		}
	}
	if age := m.Get("age_s"); age != nil {
		bits = append(bits, "measured "+s(age)+" s ago")
	}
	if pyjson.Truthy(m.Get("stale")) {
		bits = append(bits, "stale")
	}
	var guard []string
	for _, b := range bits {
		if b != "" {
			guard = append(guard, b)
		}
	}
	return strings.Join(guard, " · ")
}

// tokensLine: the session's tokens since its start.
func tokensLine(c *pyjson.Object) string {
	if c == nil {
		return ""
	}
	var bits []string
	for _, k := range [][2]string{{"input", "input"}, {"output", "output"},
		{"cache_read", "cache read"}, {"cache_write", "cache write"}, {"requests", "requests"}} {
		if c.Get(k[0]) != nil {
			bits = append(bits, pyjson.Thousands(c.Get(k[0]))+" "+k[1])
		}
	}
	if len(bits) == 0 {
		return ""
	}
	return "tokens since the start: " + strings.Join(bits, " · ") + " (read at " + HM(c.Get("at")) + ")"
}

// quotaLine: the windows of the account that serves the session.
func quotaLine(q *pyjson.Object) string {
	if q == nil {
		return ""
	}
	var bits []string
	for _, f := range pyjson.List(q.Get("windows")) {
		o := pyjson.Obj(f)
		if o == nil {
			continue
		}
		b := s(words.Wire(words.Window, o.Get("window"))) + " "
		n, ok := pyjson.Number(o.Get("utilization"))
		switch {
		case !ok:
			b += "?"
		case o.Get("unit") == "amount":
			b += pyjson.Float(n)
		default:
			b += fmt.Sprintf("%.0f%%", n)
		}
		if pyjson.Truthy(o.Get("resets_at")) {
			b += " (reset " + HM(o.Get("resets_at")) + ")"
		}
		bits = append(bits, b)
	}
	if len(bits) == 0 {
		return "quota " + s(q.Get("tool_account")) + ": no measurement"
	}
	return "quota " + s(q.Get("tool_account")) + ": " + strings.Join(bits, " · ")
}

func (g *Operations) capabilities(a A, _ *string) (Output, error) {
	sid := fmt.Sprint(g.sid)
	if a.v("session") != nil {
		sid = a.s("session")
	}
	r, raw, err := g.get("/api/v3/sessions/" + sid + "/capabilities")
	if err != nil {
		return Output{}, err
	}
	caps := pyjson.Obj(orElse(r.Get("capabilities")))
	var yes, no []string
	for _, k := range caps.Keys() {
		v := pyjson.Obj(caps.Get(k))
		if v == nil {
			continue
		}
		if pyjson.Equal(v.Get("state"), "yes") {
			yes = append(yes, k)
		} else {
			no = append(no, k)
		}
	}
	l := fmt.Sprintf("session %s: %d yes, %d no", sid, len(yes), len(no))
	if !pyjson.Truthy(r.Get("source")) {
		l += " (nothing declared by a connector)"
	}
	lines := []string{l}
	for _, k := range no {
		lines = append(lines, "no "+k+": "+OneLine(pyjson.Obj(caps.Get(k)).Get("reason"), 200))
	}
	if a.b("all") {
		for _, k := range yes {
			x := "yes " + k
			if via := pyjson.Obj(caps.Get(k)).Get("via"); pyjson.Truthy(via) {
				x += " : " + OneLine(via, 120)
			}
			lines = append(lines, x)
		}
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

// effort: `agora effort <level>` changes the reasoning effort of ITS
// session, taken at the next turn (on the server side: an action goes to the
// machine, the thread line says the change). The server's family refusal
// (claude-code sets it at spawn, cursor ties it to the model) comes back as
// is: the api.Refusal is made readable by AgoraRefusal.
func (g *Operations) effort(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", fmt.Sprintf("/api/v3/sessions/%d/effort", g.sid),
		pyjson.O("reasoning", a.v("level")))
	if err != nil {
		return Output{}, err
	}
	id := r.Get("id")
	if !r.Has("id") {
		id = "?"
	}
	return Output{Text: "ok switches to the effort " + a.s("level") + " at the next turn (action " +
		s(id) + ", " + s(words.Wire(words.ActionState, pyjson.Or(r.Get("state"), "requested"))) + ")", Raw: raw}, nil
}

// HandoffNoteLine: the output of `agora handoff-note` — the successor spawned,
// or the abandonment of the handoff (the handoff note is kept, the session
// stays in place).
func HandoffNoteLine(r *pyjson.Object) string {
	rl := pyjson.Obj(orElse(r.Get("handoff")))
	if pyjson.Equal(rl.Get("state"), "abandoned") {
		return "handoff note kept, but relay #" + s(rl.Get("id")) + " abandoned: " +
			s(pyjson.Or(rl.Get("reason"), "?")) + " — you stay in place, go on with your work"
	}
	return "ok handoff note deposited (relay #" + s(rl.Get("id")) + ") · " + s(pyjson.Or(r.Get("line"), ""))
}

func (g *Operations) handoffNote(_ A, text *string) (Output, error) {
	r, raw, err := g.sending("POST", fmt.Sprintf("/api/v3/sessions/%d/handoff-note", g.sid),
		pyjson.O("note", textOf(text)))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: HandoffNoteLine(r), Raw: raw}, nil
}
