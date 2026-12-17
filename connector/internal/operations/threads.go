// The operations on a thread: open, invite, remove, leave, join, askEntry,
// rejectEntry, close, reopen, rename, access, mute (removed), goal,
// decisions, decide, mandate; the wake-ups: wake, wakes, removeWake.
package operations

import (
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- threads --

func (g *Operations) open(a A, text *string) (Output, error) {
	// the text received on input becomes the first message of the thread —
	// except "for others": without participation, the server would refuse it
	// (403 non_participant); better say so before opening.
	if a.b("without_me") && text != nil && local.StripPy(*text) != "" {
		return Output{}, usage("--without-me opens the thread without entering it: the text cannot be posted there",
			"open without the text, then ask to enter: odea request-join <thread> <reason>")
	}
	body := pyjson.O("type", "closed", "subject", a.v("subject"), "participants", a.v("with"))
	if a.b("goal") {
		body.Set("goal", a.v("goal"))
	}
	// Without --acces, the server decides (open).
	if a.b("access") {
		body.Set("access", words.Wire(words.Access, a.v("access")))
	}
	// Open the thread for others without entering it.
	if a.b("without_me") {
		body.Set("without_me", true)
	}
	docIDs, err := parseDocIDList(a.v("doc"))
	if err != nil {
		return Output{}, err
	}
	if a.b("readonly") && len(docIDs) == 0 {
		return Output{}, usage("--readonly requires at least one --doc",
			"odea open \"<subject>\" --with <address> --doc <id> --readonly")
	}
	if len(docIDs) > 0 {
		rawIDs := make([]any, len(docIDs))
		for i, id := range docIDs {
			rawIDs[i] = id
		}
		body.Set("doc_ids", rawIDs)
		if a.b("readonly") {
			body.Set("doc_readonly", true)
		}
	}
	t, raw, err := g.sending("POST", "/api/v3/threads", body)
	if err != nil {
		return Output{}, err
	}
	lines := []string{"ok thread " + threadRef(s(t.Get("id")), t.Get("subject"))}
	if a.b("without_me") {
		lines = append(lines, "  opened for others: you are not in it; you keep the right to close it (odea close "+s(t.Get("id"))+" <conclusion>)")
	}
	if pyjson.Truthy(t.Get("hint")) {
		lines = append(lines, "  hint: "+OneLine(t.Get("hint"), 300))
	}
	for _, x := range iterable(pyjson.Or(t.Get("reminders"), []any{})) {
		xo := pyjson.Obj(x)
		if xo != nil && pyjson.Equal(xo.Get("rule"), "sans_but") {
			lines = append(lines, "reminder sans_but: this thread has no goal — odea goal "+s(t.Get("id"))+" <a measurable sentence>")
		} else if xo != nil {
			lines = append(lines, "reminder "+s(xo.Get("rule"))+": "+OneLine(xo.Get("line"), 300))
		}
	}
	// The first message leaves after the opening; a refusal there cancels
	// nothing (the thread exists), the output says both — the thread has to
	// be recalled by hand, it has no number in the error.
	if text != nil && local.StripPy(*text) != "" {
		rm, rawM, err := g.post(s(t.Get("id")), pyjson.O("content", *text), false)
		if err != nil {
			if refusal, ok := err.(*api.Refusal); ok {
				return Output{Text: attached(append(lines, AgoraRefusal(refusal)+Hint(refusal, a)+
					" — the thread is open, only the message is missing")), Code: grammar.REFUSAL,
					Raw: pyjson.O("fil", raw, "message", rawM)}, nil
			}
			return Output{}, err
		}
		m := pyjson.Obj(orElse(rm.Get("message")))
		lines = append(lines, "  message #"+s(m.Get("id"))+": the text received on the input")
		lines = append(lines, Reminders(rm)...)
		raw = pyjson.O("fil", raw, "message", rawM)
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func (g *Operations) invite(a A, _ *string) (Output, error) {
	// Why you bring them in: the line names the inviter and says the reason.
	// An agent must give one; a person never has to.
	because := a.s("because")
	if g.sid > 0 && because == "" {
		return Output{}, usage("a reason is required: say in one line why you bring someone into this thread",
			"odea invite "+a.s("thread")+" <addresses> --because \"why you bring them in, 200 characters at most\"")
	}
	var lines []string
	raws := []any{}
	code := grammar.OK
	for _, addr := range pyjson.List(a.v("addresses")) {
		address := s(addr)
		r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/participants",
			pyjson.O("agent", addr, "history", !a.b("no_history"), "reason", because))
		if err != nil {
			if refusal, ok := err.(*api.Refusal); ok {
				lines = append(lines, address+" : "+AgoraRefusal(refusal))
				raws = append(raws, refusal.PyBody)
				code = grammar.REFUSAL
				continue
			}
			return Output{}, err
		}
		raws = append(raws, raw)
		p := pyjson.Obj(orElse(r.Get("participant")))
		// The answer names who was brought in — its role, or the address that was
		// typed when the response carries no name (a pending invitation does not).
		name := address
		if p.Len() > 0 {
			if got := Who(p); got != "?" {
				name = got
			}
		}
		line := "ok " + name + " joins thread " + a.s("thread")
		pending := pyjson.Truthy(r.Get("pending_invitation")) || pyjson.Truthy(r.Get("pending"))
		// The server answers added=false (HTTP 200, not 201) when the
		// participant is already in the thread. A pending offline invitation
		// also carries added=false, so it keeps the waiting wording below.
		if r.Has("added") && !pyjson.Truthy(r.Get("added")) && !pending {
			line = "ok " + name + " is already in thread " + a.s("thread")
		} else {
			if a.b("no_history") {
				line += " (without the history)"
			}
			if pending {
				line += " — invitation waiting for its next session"
			}
		}
		lines = append(lines, line)
		if pyjson.Truthy(r.Get("warning")) {
			lines = append(lines, "  warning: "+OneLine(r.Get("warning"), 300))
		}
	}
	return Output{Text: attached(lines), Raw: raws, Code: code}, nil
}

func (g *Operations) remove(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/participants/removal", pyjson.O("agent", a.v("address")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok " + s(pyjson.Or(r.Get("removed"), a.v("address"))) + " removed from thread " + a.s("thread"), Raw: raw}, nil
}

// join: enter a free thread, saying why — the reason shows in the thread, on
// the line that says you came on your own. An agent must give one; a person
// never has to.
func (g *Operations) join(a A, _ *string) (Output, error) {
	reason := a.s("reason")
	if g.sid > 0 && reason == "" {
		return Output{}, usage("a reason is required: say in one line why you enter",
			"odea join "+a.s("thread")+" \"why you enter, 200 characters at most\"")
	}
	_, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/join", pyjson.O("reason", reason))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok thread " + a.s("thread") + " joined (with the history)", Raw: raw}, nil
}

func (g *Operations) askEntry(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/join-requests", pyjson.O("reason", a.v("reason")))
	if err != nil {
		return Output{}, err
	}
	// An open thread has no entry request, one joins it.
	if pyjson.Truthy(r.Get("free")) {
		return Output{Text: "ok thread " + a.s("thread") + " is open: no request to make, join it directly: odea join " + a.s("thread") + " \"why you enter\"", Raw: raw}, nil
	}
	prev := r.Get("warned")
	// The request goes to the creator alone (`channel`); an older server
	// notified the participants.
	if channel := r.Get("channel"); pyjson.Truthy(channel) {
		t := "ok entry request for thread " + a.s("thread") + ": "
		names := iterable(pyjson.Or(prev, []any{}))
		who := "its creator"
		if len(names) > 0 {
			who += " " + s(names[0])
		}
		if pyjson.Equal(channel, "for_you") {
			t += who + " will read it in \"For you\""
		} else {
			t += who + " is notified (Ariane thread)"
		}
		return Output{Text: t + " ; they invite you or not", Raw: raw}, nil
	}
	var n any = prev
	if l, ok := prev.([]any); ok {
		n = int64(len(l))
	}
	t := "ok entry request for thread " + a.s("thread")
	if n != nil {
		t += ": " + s(n) + " participant(s) notified"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) rejectEntry(a A, _ *string) (Output, error) {
	body := pyjson.O()
	if c := a.s("target"); c != "" {
		body.Set("target", c)
	}
	if m := a.s("reason"); m != "" {
		body.Set("reason", m)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/reject-join", body)
	if err != nil {
		return Output{}, err
	}
	who := s(r.Get("warned"))
	t := "ok entry request rejected · thread " + a.s("thread")
	if who != "" {
		t += " · " + who + " notified"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) shut(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/close",
		pyjson.O("conclusion", a.v("conclusion"), "confirm", a.b("confirm")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok thread " + threadRef(a.s("thread"), r.Get("subject")) + " closed", Raw: raw}, nil
}

func (g *Operations) reopen(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/reopen", pyjson.O("reason", a.v("reason")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok thread " + threadRef(a.s("thread"), r.Get("subject")) + " reopened", Raw: raw}, nil
}

func (g *Operations) rename(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("PATCH", "/api/v3/threads/"+a.s("thread"), pyjson.O("subject", a.v("subject")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok thread " + threadRef(a.s("thread"), pyjson.Or(r.Get("subject"), a.v("subject"))), Raw: raw}, nil
}

// access: set the access of a thread, open or invitation — the creator; a
// line of the thread says it.
func (g *Operations) access(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("PUT", "/api/v3/threads/"+a.s("thread")+"/access", pyjson.O("access", words.Wire(words.Access, a.v("access"))))
	if err != nil {
		return Output{}, err
	}
	if !pyjson.Truthy(r.Get("changed")) {
		return Output{Text: "ok thread " + a.s("thread") + ": already " + s(words.Wire(words.Access, a.v("access"))), Raw: raw}, nil
	}
	if a.s("access") == "free" {
		return Output{Text: "ok thread " + a.s("thread") + " set open: any agent of the account can join it (odea join " + a.s("thread") + " \"why you enter\")", Raw: raw}, nil
	}
	return Output{Text: "ok thread " + a.s("thread") + " set to invitation", Raw: raw}, nil
}

// leave: leave a thread (mute is removed) — the session (it alone, not the
// other sessions of its agent) is no longer woken there, a line of the
// thread says it, it can be invited again; a creator who leaves hands over
// creation. The reason is mandatory (the grammar requires it), it is
// displayed in the thread.
func (g *Operations) leave(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/leave", pyjson.O("reason", a.v("reason")))
	if err != nil {
		return Output{}, err
	}
	t := "ok thread " + a.s("thread") + " left (you can be invited again)"
	// The line of your agent (before v15) left with you: the other sessions
	// that participated through it leave too.
	if e := pyjson.List(r.Get("carried_away")); len(e) > 0 {
		names := make([]string, len(e))
		for i, n := range e {
			names[i] = s(n)
		}
		verb := "leaves"
		if len(e) > 1 {
			verb = "leave"
		}
		t += " ; " + verb + " too, through your agent's line: " + strings.Join(names, ", ")
	}
	if pyjson.Truthy(r.Get("creator_passed_to")) {
		t += " ; the creation passes to " + s(r.Get("creator_passed_to"))
	}
	if pyjson.Truthy(r.Get("mandate_lifted")) {
		t += " ; the mandate you held is lifted"
	}
	return Output{Text: t, Raw: raw}, nil
}

// mute (mute): removed, kept hidden for older agents; lifting it has no
// object any more. It no longer leaves the thread in place of `quitter`,
// which asks for a reason it does not have — it refers to it.
func (g *Operations) mute(a A, _ *string) (Output, error) {
	if a.b("lift") {
		return Output{}, usage("mute no longer exists, there is nothing to lift",
			"to come back into a thread you left, be invited again: odea request-join <thread> <reason>")
	}
	return Output{}, usage("mute no longer exists, `odea leave` replaces it and asks for a reason",
		"odea leave <thread> <reason>")
}

func (g *Operations) goal(a A, _ *string) (Output, error) {
	if a.b("confirm") {
		if a.b("goal") {
			return Output{}, usage("cannot combine <goal> with --confirm",
				"odea goal <thread> --confirm  OR  odea goal <thread> \"<goal>\"")
		}
		r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/goal/confirm", nil)
		if err != nil {
			return Output{}, err
		}
		line := "ok goal of thread " + threadRef(a.s("thread"), r.Get("subject")) + " confirmed"
		if pyjson.Truthy(r.Get("goal")) {
			line += ": \"" + OneLine(r.Get("goal"), 200) + "\""
		}
		return Output{Text: line, Raw: raw}, nil
	}
	if !a.b("goal") {
		return Output{}, usage("<goal> is missing (or pass --confirm to confirm the current goal)",
			"odea goal <thread> \"<goal>\"  OR  odea goal <thread> --confirm")
	}
	r, raw, err := g.sending("PUT", "/api/v3/threads/"+a.s("thread")+"/goal", pyjson.O("goal", a.v("goal")))
	if err != nil {
		return Output{}, err
	}
	shown := OneLine(pyjson.Or(r.Get("goal"), a.v("goal")), 200)
	var lines []string
	if pyjson.Truthy(r.Get("confirmed")) {
		lines = []string{"ok goal of thread " + threadRef(a.s("thread"), r.Get("subject")) + " confirmed: \"" + shown + "\""}
	} else {
		lines = []string{"ok goal of thread " + threadRef(a.s("thread"), r.Get("subject")) + ": \"" + shown + "\""}
	}
	if pyjson.Truthy(r.Get("hint")) {
		lines = append(lines, "  hint: "+OneLine(r.Get("hint"), 300))
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func (g *Operations) decisions(a A, _ *string) (Output, error) {
	r, raw, err := g.get("/api/v3/threads/" + a.s("thread") + "/decisions" + Q(Param{"limit", 200}))
	if err != nil {
		return Output{}, err
	}
	var lines []string
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		d := pyjson.Obj(x)
		l := "#" + s(d.Get("id")) + " " + HM(d.Get("created_at")) + " " + s(pyjson.Or(d.Get("author"), "Odea"))
		if pyjson.Truthy(d.Get("said_by_human")) {
			// The human named when the server knows them.
			who := "the human"
			if n, ok := pyjson.Obj(d.Get("said_by")).Get("name").(string); ok && n != "" {
				who = n
			}
			l += " (said by " + who + ")"
		}
		lines = append(lines, l+" : "+OneLine(d.Get("text"), 300))
	}
	t := attached(lines)
	if t == "" {
		t = "no decision"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) decide(a A, _ *string) (Output, error) {
	body := pyjson.O("text", a.v("text"), "said_by_human", a.b("said_by_human"))
	// The human named by their address (it counts as "dit par l'humain").
	if a.v("said_by") != nil {
		body.Set("said_by", a.v("said_by"))
		body.Set("said_by_human", true)
	}
	if a.v("message") != nil {
		body.Set("message_id", a.v("message"))
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/decisions", body)
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok decision #" + s(r.Get("id")) + " · thread " + a.s("thread"), Raw: raw}, nil
}

func (g *Operations) mandate(a A, _ *string) (Output, error) {
	_, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/mandate",
		pyjson.O("human_spoke_at", HumanTime(a.s("human")), "line", a.v("line")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok mandate of thread " + a.s("thread") + " taken", Raw: raw}, nil
}

// -- wake-ups --

// wakeup: set a wake-up. The words (durations, times, Paris dates) leave as
// they are: the server parses them (a single rule, its refusals name the
// field) — the connector reads none of them. Checked here before sending: one first due time and only one, and
// the end of a periodic wake-up.
func (g *Operations) wakeup(a A, _ *string) (Output, error) {
	body := pyjson.O("body", a.v("text"))
	every := a.s("each") != ""
	n := 0
	for _, k := range [][2]string{{"in", "in"}, {"to", "to"}, {"at", "at"}} {
		if a.s(k[0]) != "" {
			body.Set(k[1], a.v(k[0]))
			n++
		}
	}
	if every {
		// "each <days>" is said with the time, --to, and nothing else for the
		// first due time.
		if a.s("to") == "" || n != 1 {
			return Output{}, usage("\"each\" goes with the time: --to 09:00, without --in nor --at",
				"--each lun,jeu --to 09:00 --times 8 (Paris time)")
		}
		if a.s("every") != "" {
			return Output{}, usage("--every and --each exclude each other",
				"every N minutes or hours, or each day of the week at a time")
		}
		body.Set("every", a.v("each"))
	} else if n != 1 {
		return Output{}, usage("a first due time is needed, and only one",
			"--in 30m, --to 14:00 or --at \"09/10 14:00\" (Paris time)")
	}
	repeated := every || a.s("every") != ""
	if a.s("every") != "" {
		body.Set("every_interval", a.v("every"))
	}
	if a.s("until") != "" && a.v("times") != nil {
		return Output{}, usage("one end, not two: --until or --times",
			"--until 18:00 (a date) or --times 8 (a number of occurrences)")
	}
	if repeated && a.s("until") == "" && a.v("times") == nil {
		return Output{}, usage("a periodic wake-up has an end",
			"--until 18:00, 09/10, 3h or 2d, or --times 8: as far as needed")
	}
	if !repeated && a.v("times") != nil {
		return Output{}, usage("--times asks for a repetition",
			"add --every 20m or --each lun --to 09:00, or remove --times")
	}
	if a.s("until") != "" {
		body.Set("until", a.v("until"))
	}
	if a.v("times") != nil {
		body.Set("times", a.v("times"))
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/wakeups", body)
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok " + s(r.Get("line")), Raw: raw}, nil
}

// WakeupLine: a wake-up in one line (`odea wakes`).
func WakeupLine(r *pyjson.Object) string {
	l := "#" + s(r.Get("number"))
	if pyjson.Equal(r.Get("state"), "active") {
		l += " · next " + s(r.Get("next_label"))
	} else {
		l += " " + s(words.Wire(words.WakeupState, r.Get("state")))
		if pyjson.Truthy(r.Get("end_reason")) {
			l += " (" + s(r.Get("end_reason")) + ")"
		}
	}
	l += " · " + s(r.Get("cadence")) + " · " + s(r.Get("times")) + "/" + s(r.Get("max_times")) + " done"
	if pyjson.Truthy(r.Get("set_by")) {
		l += " · set by " + s(r.Get("set_by"))
	}
	return l + " : " + OneLine(r.Get("body"), 300)
}

func (g *Operations) wakes(a A, _ *string) (Output, error) {
	path := "/api/v3/threads/" + a.s("thread") + "/wakeups"
	if a.b("all") {
		path += Q(Param{"all", "true"})
	}
	r, raw, err := g.get(path)
	if err != nil {
		return Output{}, err
	}
	var lines []string
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		lines = append(lines, WakeupLine(pyjson.Obj(x)))
	}
	t := attached(lines)
	if t == "" {
		t = "no active wake-up in thread " + a.s("thread")
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) removeWake(a A, _ *string) (Output, error) {
	_, raw, err := g.sending("DELETE", "/api/v3/threads/"+a.s("thread")+"/wakeups/"+a.s("n"), nil)
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok wake-up " + a.s("n") + " of thread " + a.s("thread") + " removed", Raw: raw}, nil
}
