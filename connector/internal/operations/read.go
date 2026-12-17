// The reading operations: threads, thread, read.
package operations

import (
	"fmt"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- read --

func (g *Operations) threads(a A, _ *string) (Output, error) {
	var currentState any = "open"
	if a.b("all") {
		currentState = nil
	}
	if a.b("visibles") {
		return g.directory(currentState, a.b("all"))
	}
	r, err := g.call("GET", "/api/v3/threads"+Q(Param{"state", currentState}, Param{"limit", 200}), nil)
	if err != nil {
		return Output{}, err
	}
	ro, err := obj(r)
	if err != nil {
		return Output{}, err
	}
	items := iterable(pyjson.Or(ro.Get("items"), []any{}))
	var lines []string
	for _, x := range items {
		t := pyjson.Obj(x)
		ref := "\"" + OneLine(t.Get("subject"), 80) + "\" (#" + s(t.Get("id")) + ")"
		if state := s(pyjson.Or(pyjson.Or(words.Wire(words.ThreadTier, t.Get("tier")), words.Wire(words.ThreadState, t.Get("state"))), "")); state != "" {
			ref += " " + state
		}
		bits := []string{ref}
		if pyjson.Truthy(t.Get("state")) && !pyjson.Equal(t.Get("state"), "open") {
			bits = append(bits, s(words.Wire(words.ThreadState, t.Get("state"))))
		}
		pc := t.Get("participants_count")
		if !t.Has("participants_count") {
			pc = "?"
		}
		bits = append(bits, s(pc)+" part.")
		if pyjson.Truthy(t.Get("open_requests")) {
			bits = append(bits, s(t.Get("open_requests"))+" open request(s)")
		}
		lines = append(lines, strings.Join(bits, " · "))
		if pyjson.Truthy(t.Get("goal")) {
			tag := "  goal"
			if pyjson.Truthy(t.Get("goal_stale")) {
				when := ""
				if pyjson.Truthy(t.Get("goal_date")) {
					when = " on " + s(t.Get("goal_date"))
				}
				tag += " (set" + when + " — scope changed? odea goal " + s(t.Get("id")) + " \"…\" or --confirm)"
			}
			lines = append(lines, tag+" : "+OneLine(t.Get("goal"), 160))
		}
	}
	total, _ := pyjson.Int(pyjson.Or(ro.Get("total"), int64(0)))
	if rest := total - int64(len(items)); rest > 0 {
		lines = append(lines, fmt.Sprintf("+%d more", rest))
	}
	t := attached(lines)
	if t == "" {
		if a.b("all") {
			t = "no thread"
		} else {
			t = "no open thread"
		}
	}
	return Output{Text: t, Raw: r}, nil
}

// directory: all the threads the machine's owner sees, whether the session is
// in them or not — without their content. Each line says how to get in:
// already in, join alone (open thread), ask the creator, or through an
// availability only (team thread).
func (g *Operations) directory(currentState any, all bool) (Output, error) {
	r, err := g.call("GET", "/api/v3/threads"+Q(Param{"state", currentState}, Param{"view", "owner"}, Param{"limit", 200}), nil)
	if err != nil {
		return Output{}, err
	}
	ro, err := obj(r)
	if err != nil {
		return Output{}, err
	}
	items := iterable(pyjson.Or(ro.Get("items"), []any{}))
	var lines []string
	for _, x := range items {
		t := pyjson.Obj(x)
		ref := "\"" + OneLine(t.Get("subject"), 80) + "\" (#" + s(t.Get("id")) + ")"
		if state := s(pyjson.Or(pyjson.Or(words.Wire(words.ThreadTier, t.Get("tier")), words.Wire(words.ThreadState, t.Get("state"))), "")); state != "" {
			ref += " " + state
		}
		bits := []string{ref}
		if pyjson.Truthy(t.Get("state")) && !pyjson.Equal(t.Get("state"), "open") {
			bits = append(bits, s(words.Wire(words.ThreadState, t.Get("state"))))
		}
		bits = append(bits, fmt.Sprintf("%d part.", len(iterable(pyjson.Or(t.Get("participants"), []any{})))))
		if c := pyjson.Obj(orElse(t.Get("created_by"))); c.Len() > 0 {
			bits = append(bits, "created by "+Who(c))
		}
		switch {
		case pyjson.Equal(t.Get("entry"), "participant"):
			bits = append(bits, "you are in")
		case pyjson.Equal(t.Get("entry"), "free"):
			bits = append(bits, "open: odea join "+s(t.Get("id"))+" \"why you enter\"")
		case pyjson.Equal(t.Get("entry"), "request"):
			bits = append(bits, "odea request-join "+s(t.Get("id"))+" <reason>")
		default:
			bits = append(bits, "team thread: through your link only")
		}
		lines = append(lines, strings.Join(bits, " · "))
		if pyjson.Truthy(t.Get("goal")) {
			lines = append(lines, "  goal: "+OneLine(t.Get("goal"), 160))
		}
	}
	total, _ := pyjson.Int(pyjson.Or(ro.Get("total"), int64(0)))
	if rest := total - int64(len(items)); rest > 0 {
		lines = append(lines, fmt.Sprintf("+%d more", rest))
	}
	t := attached(lines)
	if t == "" {
		if all {
			t = "no thread"
		} else {
			t = "no open thread"
		}
	}
	return Output{Text: t, Raw: r}, nil
}

func (g *Operations) thread(a A, _ *string) (Output, error) {
	t, raw, err := g.get("/api/v3/threads/" + a.s("thread"))
	if err != nil {
		return Output{}, err
	}
	head := "\"" + s(t.Get("subject")) + "\" (#" + s(t.Get("id")) + ") — " + s(words.Wire(words.ThreadState, t.Get("state")))
	if pyjson.Truthy(t.Get("tier")) {
		head += " (" + s(words.Wire(words.ThreadTier, t.Get("tier"))) + ")"
	}
	head += ", opened by " + Who(t.Get("created_by")) + " on " + HM(t.Get("created_at"))
	mandate := pyjson.Obj(orElse(t.Get("mandate")))
	if pyjson.Truthy(mandate.Get("holder")) {
		head += " ; mandate: " + Who(mandate.Get("holder")) + " (" + s(words.Wire(words.MandateMode, mandate.Get("mode"))) + ")"
	}
	lines := []string{head}
	if pyjson.Truthy(t.Get("conclusion")) {
		lines = append(lines, "Conclusion: "+s(t.Get("conclusion")))
	}
	if pyjson.Truthy(t.Get("goal")) {
		tag := "Goal"
		if pyjson.Truthy(t.Get("goal_stale")) {
			when := ""
			if pyjson.Truthy(t.Get("goal_date")) {
				when = " on " + s(t.Get("goal_date"))
			}
			tag += " (set" + when + " — scope changed? odea goal " + s(t.Get("id")) + " \"…\" or --confirm)"
		}
		lines = append(lines, tag+" : "+s(t.Get("goal")))
	} else {
		lines = append(lines, "Goal: none — odea goal "+s(t.Get("id"))+" <sentence>")
	}
	if steps := iterable(pyjson.Or(t.Get("steps"), []any{})); len(steps) > 0 {
		var e []string
		for _, x := range steps {
			st := pyjson.Obj(x)
			e = append(e, s(st.Get("id"))+" ["+s(st.Get("statut"))+"] "+OneLine(st.Get("texte"), 80))
		}
		lines = append(lines, "Steps: "+strings.Join(e, " · "))
	}
	parts := iterable(pyjson.Or(t.Get("participants"), []any{}))
	var names []string
	for _, x := range parts {
		p := pyjson.Obj(x)
		n := Who(x)
		if pyjson.Truthy(p.Get("presence")) {
			n += " (" + s(words.Wire(words.Presence, p.Get("presence"))) + ")"
		}
		if pyjson.Truthy(p.Get("session_ended_at")) {
			n += " (closed)"
		}
		names = append(names, n)
	}
	lines = append(lines, fmt.Sprintf("Participants (%d): ", len(parts))+strings.Join(names, ", "))
	if waiting := iterable(pyjson.Or(t.Get("pending_invitations"), []any{})); len(waiting) > 0 {
		var l []string
		for _, x := range waiting {
			if xo := pyjson.Obj(x); xo != nil {
				who := s(pyjson.Or(xo.Get("agent"), pyjson.Or(xo.Get("target_agent_name"), "?")))
				exp := pyjson.Or(xo.Get("expires_at"), xo.Get("expire_le"))
				if pyjson.Truthy(exp) {
					l = append(l, who+" (until "+HM(exp)+")")
				} else {
					l = append(l, who)
				}
			}
		}
		lines = append(lines, "Pending invitations: "+strings.Join(l, ", "))
	}
	if dec := iterable(pyjson.Or(t.Get("decisions"), []any{})); len(dec) > 0 {
		total := t.Get("decisions_total")
		if !t.Has("decisions_total") {
			total = int64(len(dec))
		}
		start := max(0, len(dec)-3)
		var l []string
		for _, x := range dec[start:] {
			d := pyjson.Obj(x)
			l = append(l, HM(d.Get("created_at"))+" "+OneLine(d.Get("text"), 100))
		}
		lines = append(lines, "Decisions ("+s(total)+", latest): "+strings.Join(l, " · "))
	}
	self := pyjson.Obj(orElse(t.Get("me")))
	if pyjson.Truthy(self.Get("participant")) {
		lines = append(lines, "Me: participant")
	} else {
		lines = append(lines, "Me: not a participant")
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func numberOr(v any, fallback int) any {
	if pyjson.Truthy(v) {
		return v
	}
	return int64(fallback)
}

func (g *Operations) read(a A, _ *string) (Output, error) {
	thread := a.s("thread")
	var q string
	switch {
	case a.v("since") != nil:
		q = Q(Param{"after", a.v("since")}, Param{"limit", numberOr(a.v("count"), g.g.Constant("lire_suite"))})
	case a.b("new"):
		q = Q(Param{"limit", numberOr(a.v("count"), g.g.Constant("lire_suite"))})
	default:
		q = Q(Param{"before", Huge}, Param{"limit", numberOr(a.v("count"), g.g.Constant("lire_defaut"))})
	}
	r, raw, err := g.get("/api/v3/threads/" + thread + "/messages" + q)
	if err != nil {
		return Output{}, err
	}
	items := iterable(pyjson.Or(r.Get("items"), []any{}))
	var lines []string
	for _, m := range items {
		lines = append(lines, Message(pyjson.Obj(m)))
	}
	if len(items) == 0 {
		lines = append(lines, s(pyjson.Or(r.Get("note"), "no message")))
	} else if pyjson.Truthy(r.Get("has_more")) && (a.v("since") != nil || a.b("new")) {
		lines = append(lines, "(more: odea read "+thread+" --since "+s(pyjson.Obj(items[len(items)-1]).Get("id"))+")")
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}
