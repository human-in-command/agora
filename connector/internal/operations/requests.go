// The request operations: request, ask, requests, show-request, status,
// withdraw-request, take and release (announcement).
package operations

import (
	"fmt"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- requests --

func (g *Operations) commonRequest(a A, text *string, recipients []any, question bool) (Output, error) {
	requested := pyjson.New()
	if question {
		requested.Set("question", true)
	}
	// An announcement targets the whole team, without a named recipient.
	if a.b("team") {
		if len(recipients) > 0 {
			return Output{}, usage("--team with --to", "an announcement targets the whole team: remove --to")
		}
		requested.Set("announcement", true)
	}
	if len(recipients) > 0 {
		requested.Set("recipients", recipients)
	}
	opts := pyjson.List(a.v("option"))
	if len(opts) > 0 {
		requested.Set("options", a.v("option"))
	}
	if a.v("recommend") != nil {
		if len(opts) == 0 {
			return Output{}, usage("--recommend without --option", "provide options first")
		}
		reco, _ := pyjson.Int(a.v("recommend"))
		if reco < 1 || reco > int64(len(opts)) {
			return Output{}, usage(fmt.Sprintf("--recommend %d: there are %d option(s), numbered from 1", reco, len(opts)),
				"fix --recommend")
		}
		requested.Set("recommended", reco-1)
	}
	if rems := pyjson.List(a.v("replaces")); len(rems) > 0 {
		requested.Set("replaces", rems)
	}
	if a.b("additional") {
		requested.Set("additional", true)
	}
	if a.b("confirm") {
		requested.Set("confirm", true)
	}
	body := pyjson.O("content", textOf(text), "request", requested)
	if a.b("summary") {
		body.Set("summary", a.v("summary"))
	}
	r, raw, err := g.post(a.s("thread"), body, false)
	if err != nil {
		return Output{}, err
	}
	m := pyjson.Obj(orElse(r.Get("message")))
	lines := []string{"ok request #" + s(m.Get("id")) + " · thread " + a.s("thread")}
	req := pyjson.Obj(orElse(m.Get("request")))
	var dest []string
	for _, x := range iterable(pyjson.Or(req.Get("recipients"), []any{})) {
		if xo := pyjson.Obj(x); xo != nil {
			dest = append(dest, OneLine(xo.Get("line"), 120))
		}
	}
	if len(dest) > 0 {
		lines = append(lines, "to: "+strings.Join(dest, " · "))
	}
	if an := pyjson.Obj(req.Get("announcement")); an != nil {
		lines = append(lines, AnnouncementLine(an))
	}
	lines = append(lines, Reminders(r)...)
	if pyjson.Truthy(r.Get("unwoken_note")) {
		lines = append(lines, OneLine(r.Get("unwoken_note"), 400))
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func (g *Operations) ask(a A, text *string) (Output, error) {
	return g.commonRequest(a, text, pyjson.List(a.v("to")), false)
}

// question asks a human of the thread a question: `--to` names them; without
// it, the server targets the only human of the thread (several:
// destinataire_requis, with the list). Nothing is hardcoded on the machine
// side.
func (g *Operations) question(a A, text *string) (Output, error) {
	var dest []any
	if a.b("to") {
		dest = []any{a.v("to")}
	}
	return g.commonRequest(a, text, dest, true)
}

func (g *Operations) requests(a A, _ *string) (Output, error) {
	currentState := "ouvertes"
	if a.b("all") {
		currentState = "toutes"
	}
	path := "/api/v3/me/requests"
	if a.v("thread") != nil {
		path = "/api/v3/threads/" + a.s("thread") + "/requests"
	}
	r, raw, err := g.get(path + Q(Param{"state", words.Wire(words.RequestList, currentState)}, Param{"limit", 200}))
	if err != nil {
		return Output{}, err
	}
	items := iterable(pyjson.Or(r.Get("items"), []any{}))
	var lines []string
	for _, x := range items {
		d := pyjson.Obj(x)
		thread := pyjson.Obj(orElse(d.Get("thread")))
		var orElseValue string
		if thread.Len() > 0 {
			orElseValue = "thread " + s(thread.Get("id")) + " \"" + OneLine(thread.Get("subject"), 50) + "\""
		} else {
			orElseValue = "thread " + s(d.Get("thread_id"))
		}
		mine := pyjson.Obj(orElse(d.Get("mine"))).Get("state")
		req := pyjson.Obj(orElse(d.Get("request")))
		var e string
		if an := pyjson.Obj(req.Get("announcement")); an != nil {
			e = AnnouncementLine(an)
		} else if pyjson.Truthy(mine) {
			e = "me: " + s(words.Wire(words.RequestState, mine))
		} else {
			o := req.Get("open")
			if !req.Has("open") {
				o = "?"
			}
			e = s(o) + " open"
		}
		lines = append(lines, "#"+s(d.Get("id"))+" "+orElseValue+" · from "+Who(d.Get("author"))+" "+
			HM(d.Get("created_at"))+" · "+e+" — "+OneLine(pyjson.Or(d.Get("summary"), d.Get("content")), 100))
	}
	total, _ := pyjson.Int(pyjson.Or(r.Get("total"), int64(0)))
	if rest := total - int64(len(items)); rest > 0 {
		lines = append(lines, fmt.Sprintf("+%d more", rest))
	}
	t := attached(lines)
	if t == "" {
		t = "no requests"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) requested(a A, _ *string) (Output, error) {
	d, raw, err := g.get("/api/v3/requests/" + a.s("message"))
	if err != nil {
		return Output{}, err
	}
	thread := pyjson.Obj(orElse(d.Get("thread")))
	lines := []string{"request #" + s(d.Get("id")) + " · thread " + s(thread.Get("id")) + " \"" + OneLine(thread.Get("subject"), 60) + "\" " +
		"· from " + Who(d.Get("author")) + " " + HM(d.Get("created_at")),
		s(pyjson.Or(d.Get("content"), ""))}
	lines = append(lines, Options(d)...)
	req := pyjson.Obj(orElse(d.Get("request")))
	for _, l := range SplitLines(s(pyjson.Or(req.Get("text"), ""))) {
		lines = append(lines, "  → "+l)
	}
	if rep := pyjson.Obj(d.Get("answer")); rep != nil {
		var opts []string
		for _, x := range iterable(pyjson.Or(rep.Get("options"), []any{})) {
			opts = append(opts, s(x))
		}
		body := strings.Join(opts, ", ")
		if pyjson.Truthy(rep.Get("options")) && pyjson.Truthy(rep.Get("body")) {
			body += " — "
		}
		body += s(pyjson.Or(rep.Get("body"), ""))
		lines = append(lines, "answer from "+Who(rep.Get("answered_by"))+" "+HM(rep.Get("answered_at"))+": "+OneLine(body, 400))
	}
	if ret := pyjson.Obj(d.Get("removal")); ret != nil {
		lines = append(lines, "withdrawn "+HM(ret.Get("removed_at"))+": "+OneLine(ret.Get("reason"), 120))
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func (g *Operations) status(a A, _ *string) (Output, error) {
	body := pyjson.O("state", words.Wire(words.RequestState, a.v("state")))
	if a.v("eta") != nil {
		body.Set("eta_minutes", a.v("eta"))
	}
	if a.b("result") {
		body.Set("result", a.v("result"))
	}
	r, raw, err := g.sending("POST", "/api/v3/requests/"+a.s("message")+"/status", body)
	if err != nil {
		return Output{}, err
	}
	line := pyjson.Or(pyjson.Obj(orElse(r.Get("status"))).Get("line"), words.Wire(words.RequestState, a.v("state")))
	return Output{Text: "ok request #" + a.s("message") + " · " + OneLine(line, 200), Raw: raw}, nil
}

func (g *Operations) withdrawRequest(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/requests/"+a.s("message")+"/withdraw", pyjson.O("reason", a.v("reason")))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok request #" + a.s("message") + " withdrawn · thread " + s(r.Get("thread_id")), Raw: raw}, nil
}

// AnnouncementLine: "team announcement <team> — available" or "… — taken by
// <name>".
func AnnouncementLine(an *pyjson.Object) string {
	team := pyjson.Obj(orElse(an.Get("team")))
	return "team announcement " + s(pyjson.Or(team.Get("name"), "?")) + " — " +
		s(pyjson.Or(an.Get("line"), "?"))
}

// take: volunteer for an announcement.
func (g *Operations) take(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/requests/"+a.s("message")+"/take", pyjson.New())
	if err != nil {
		return Output{}, err
	}
	return Output{Text: TakenLine(a.s("message"), r), Raw: raw}, nil
}

// TakenLine: the output of `odea take` — the announcement, its thread
// and, if the taking opened it, the 1-1 thread with the announcer.
func TakenLine(m string, r *pyjson.Object) string {
	line := "ok announcement #" + m + " · " + AnnouncementLine(pyjson.Obj(orElse(r.Get("announcement")))) +
		" · thread " + s(r.Get("thread_id"))
	if thread := r.Get("liaison_thread_id"); pyjson.Truthy(thread) {
		line += " · 1-1 thread #" + s(thread)
	}
	return line
}

// release: give back a taken announcement; it becomes available again.
func (g *Operations) release(a A, _ *string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/requests/"+a.s("message")+"/release", pyjson.New())
	if err != nil {
		return Output{}, err
	}
	line := AnnouncementLine(pyjson.Obj(orElse(r.Get("announcement"))))
	return Output{Text: "ok announcement #" + a.s("message") + " released · " + line, Raw: raw}, nil
}
