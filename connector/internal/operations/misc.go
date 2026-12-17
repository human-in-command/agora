// The other operations: pulse, signal, breadcrumbs.
package operations

import (
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- the others --

// stateLabels: the plain label of a raw state from `domain/pulse.py`
// (`listening`, `busy`, `unreachable`, `inactive`, `ended`) — same
// words as the front's `ETAT_SESSION` (`static/js/noyau.js`), `inactive`
// shown as "unreachable" like there (the pulse does not need to tell them
// apart, only expiry does on the server side).
var stateLabels = map[string]string{
	"listening":   "listening",
	"busy":        "busy",
	"hibernated":  "standby (wakes on a human message, or one that asks it something)",
	"unreachable": "unreachable",
	"inactive":    "unreachable",
	"ended":       "ended",
	// One state, its reason beside it (#895): an open session that cannot
	// answer for now.
	"will_not_answer": "will not answer for now",
}

// answerClause: why a session will not answer for now, in one clause. The
// server decided and said why; this only puts it in words.
func answerClause(a *pyjson.Object) string {
	if a == nil {
		return ""
	}
	switch s(a.Get("reason")) {
	case "subscription_suspended":
		return "its subscription is suspended by its owner"
	case "subscription_paused":
		if until := s(a.Get("until")); until != "" {
			return "its subscription is out of credit or paused, until " + clockOf(until)
		}
		return "its subscription is out of credit or paused"
	}
	return ""
}

// clockOf: a moment at a glance, HH:MM (Paris time) the same day, the date and
// the time otherwise; the value as is when it cannot be read.
func clockOf(value string) string {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return value
	}
	local := t.In(Paris)
	now := Now().In(Paris)
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("2006-01-02 15:04")
}

// stateLabel: the plain word, or the raw value if unknown (a never seen
// state must not disappear silently).
func stateLabel(raw string) string {
	if l, ok := stateLabels[raw]; ok {
		return l
	}
	return raw
}

// cutEnd: the reason of a failed termination, held in one pulse line.
func cutEnd(d string) string {
	r := []rune(d)
	if len(r) <= 80 {
		return d
	}
	return string(r[:79]) + "…"
}

// sessionQuadruplet formats the coherent machine · tool · subscription · model
// address suffix for a pulse session line when subscription or model metadata
// is present on the session payload.
func sessionQuadruplet(ag, se *pyjson.Object) string {
	account := strings.TrimSpace(s(pyjson.Or(pyjson.Or(se.Get("account_label"), se.Get("provider")), "")))
	model := strings.TrimSpace(s(pyjson.Or(se.Get("model"), "")))
	if account == "" && model == "" {
		return ""
	}
	var parts []string
	if m := strings.TrimSpace(s(pyjson.Or(ag.Get("machine"), ""))); m != "" {
		parts = append(parts, m)
	}
	if tool := strings.TrimSpace(s(pyjson.Or(ag.Get("agent_type"), ""))); tool != "" {
		parts = append(parts, tool)
	}
	if account != "" {
		parts = append(parts, account)
	}
	if model != "" {
		parts = append(parts, model)
	}
	return strings.Join(parts, " · ")
}

func (g *Operations) pulse(a A, _ *string) (Output, error) {
	r, raw, err := g.get("/api/v3/pulse" + Q(Param{"machine", a.v("machine")}, Param{"agent", a.v("agent")}, Param{"limit", 200}))
	if err != nil {
		return Output{}, err
	}
	var lines []string
	without := 0
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		ag := pyjson.Obj(x)
		sessions := iterable(pyjson.Or(ag.Get("sessions"), []any{}))
		if len(sessions) == 0 {
			without++
			continue
		}
		for _, y := range sessions {
			se := pyjson.Obj(y)
			t := s(ag.Get("handle"))
			hasCode := pyjson.Truthy(se.Get("code"))
			if hasCode {
				t += "#" + s(se.Get("code"))
			}
			if role := se.Get("role"); pyjson.Truthy(role) {
				t += " \"" + s(role) + "\""
			}
			if !hasCode {
				t += " #" + s(pyjson.Or(se.Get("session_id"), se.Get("id")))
			}
			state := stateLabel(s(pyjson.Or(se.Get("state"), "?")))
			if c := answerClause(pyjson.Obj(se.Get("answer"))); c != "" {
				state += " : " + c
			}
			bits := []string{t, state}
			if quad := sessionQuadruplet(ag, se); quad != "" {
				bits = append(bits, quad)
			}
			// the tool is disconnected on the session's machine.
			if d := pyjson.Obj(se.Get("disconnection")); d != nil && pyjson.Truthy(d.Get("body")) {
				bits[1] += " : " + s(d.Get("body"))
			}
			// a guard of its connector refuses to deliver to it.
			if lb := pyjson.Obj(se.Get("delivery_blocked")); lb != nil && pyjson.Truthy(lb.Get("reason")) {
				bits[1] += " : delivery blocked: " + s(lb.Get("reason"))
			}
			if pyjson.Truthy(se.Get("presence")) {
				p := s(words.Wire(words.Presence, se.Get("presence")))
				if pyjson.Truthy(se.Get("presence_note")) {
					p += " (" + s(se.Get("presence_note")) + ")"
				}
				bits = append(bits, p)
			}
			// the requested termination of the session (or its recent
			// failure, which a termination without thread asks again) reads
			// in the pulse.
			if end := pyjson.Obj(se.Get("end")); end != nil {
				if s(end.Get("state")) == "failed" {
					l := "end failed (action " + s(end.Get("action")) + ")"
					if d := s(end.Get("reason")); d != "" {
						l += " : " + cutEnd(d)
					}
					bits = append(bits, l)
				} else {
					bits = append(bits, "end requested (action "+s(end.Get("action"))+")")
				}
			}
			lines = append(lines, strings.Join(bits, " · "))
		}
	}
	if without > 0 {
		lines = append(lines, fmt.Sprintf("+%d agent(s) without an open session", without))
	}
	t := attached(lines)
	if t == "" {
		t = "nobody"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) sign(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/breadcrumbs", pyjson.O("to", a.v("address"), "thread_id", a.v("thread"), "line", a.v("line")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok signaled " + s(pyjson.Or(r.Get("to"), a.v("address"))) + " · thread " + a.s("thread"), Raw: raw}, nil
}

func (g *Operations) breadcrumbs(a A, _ *string) (Output, error) {
	var items []any
	more := 0
	var tail any
	if a.v("since") != nil {
		r, _, err := g.get("/api/v3/breadcrumbs" + Q(Param{"after", a.v("since")}, Param{"limit", 50}))
		if err != nil {
			return Output{}, err
		}
		items = iterable(pyjson.Or(r.Get("items"), []any{}))
		if pyjson.Truthy(r.Get("has_more")) {
			tail = r.Get("next_cursor")
		}
	} else {
		var cursorMark any
		for i := 0; i < BreadcrumbPages; i++ {
			r, _, err := g.get("/api/v3/breadcrumbs" + Q(Param{"after", cursorMark}, Param{"limit", 200}))
			if err != nil {
				return Output{}, err
			}
			items = append(items, iterable(pyjson.Or(r.Get("items"), []any{}))...)
			if !pyjson.Truthy(r.Get("has_more")) || !pyjson.Truthy(r.Get("next_cursor")) {
				break
			}
			cursorMark = r.Get("next_cursor")
		}
		more = max(0, len(items)-BreadcrumbsShown)
		items = items[more:]
	}
	var lines []string
	if more > 0 {
		lines = append(lines, fmt.Sprintf("(+%d older)", more))
	}
	for _, x := range items {
		e := pyjson.Obj(x)
		lines = append(lines, "#"+s(e.Get("id"))+" "+HM(e.Get("created_at"))+" "+OneLine(e.Get("line"), 300))
	}
	if pyjson.Truthy(tail) {
		lines = append(lines, "(more: odea breadcrumbs --since "+s(tail)+")")
	}
	t := attached(lines)
	if t == "" {
		t = "nothing"
	}
	if items == nil {
		items = []any{}
	}
	return Output{Text: t, Raw: pyjson.O("items", items)}, nil
}
