// The code gateway: `agora passerelle <fil>` — create a single-use code for
// a guest without an account, display it again as long as it has not been
// used, revoke it, or make another one for the same guest. A participant of
// the thread, on its own: the same route as the thread's button.
package operations

import (
	"strings"

	"agora/connector/internal/pyjson"
)

var gatewayStates = map[string]string{
	"to_activate": "code to share", "active": "joined", "expired": "expired", "revoked": "revoked",
}

// gatewayLine: "#3 Jean (guest) · joined · until 2026-11-21 10:00 UTC".
func gatewayLine(p *pyjson.Object) string {
	currentState := pyjson.Str(p.Get("state"))
	if l, ok := gatewayStates[currentState]; ok {
		currentState = l
	}
	exp := pyjson.Str(p.Get("expires_on"))
	if len(exp) >= 16 {
		exp = strings.Replace(exp[:16], "T", " ", 1) + " UTC"
	}
	l := "#" + pyjson.Str(p.Get("id")) + " " + pyjson.Str(p.Get("name")) + " (guest) · " + currentState + " · until " + exp
	if pyjson.Truthy(p.Get("permissions")) {
		l += " · " + pyjson.Str(p.Get("permissions"))
	}
	switch pyjson.Str(p.Get("history_scope")) {
	case "all":
		l += " · reads full history"
	case "since_entry", "since_creation":
		l += " · reads since joining"
	}
	if ru := pyjson.Str(p.Get("read_up_to")); ru != "" && ru != "0" {
		l += " · read up to #" + ru
	}
	if pyjson.Truthy(p.Get("code")) {
		l += "\n   code: " + pyjson.Str(p.Get("code")) + "\n   link: " + pyjson.Str(p.Get("link"))
	}
	return l
}

// proposalLine: "#7 Agent guest (guest) · pending approval · 168h", then the
// server's own explanation.
func proposalLine(p *pyjson.Object) string {
	action := pyjson.Str(p.Get("action"))
	status := "pending approval"
	if action == "rearm" || action == "extend" || action == "revoke" {
		status = action + " · pending approval"
	}
	l := "#" + pyjson.Str(p.Get("id")) + " " + pyjson.Str(p.Get("name")) + " (guest) · " + status
	if action != "revoke" {
		l += " · " + pyjson.Str(p.Get("duration_h")) + "h"
		if pyjson.Truthy(p.Get("permissions")) {
			l += " · " + pyjson.Str(p.Get("permissions"))
		}
		switch pyjson.Str(p.Get("history_scope")) {
		case "all":
			l += " · reads full history"
		case "since_creation", "since_entry":
			l += " · reads since joining"
		}
	}
	if m := pyjson.Str(p.Get("message")); m != "" {
		l += "\n" + m
	}
	return l
}

// withSend: the line, then the short message to pass on (code, entry link,
// link to the guide served by Agora) if the code can still be used; the full
// doc stays behind --doc. An older server (without to_send): the full doc,
// as before.
func withSend(p *pyjson.Object) string {
	if !pyjson.Truthy(p.Get("to_send")) {
		return withDoc(p)
	}
	return gatewayLine(p) + "\n\nto send to the guest (private channel):\n" + pyjson.Str(p.Get("to_send")) +
		"\n\n(full doc, code included: --doc " + pyjson.Str(p.Get("id")) + ")"
}

// withDoc: the line, then the full agent doc if the code can still be used.
func withDoc(p *pyjson.Object) string {
	l := gatewayLine(p)
	if pyjson.Truthy(p.Get("to_send")) {
		l += "\n\nto send to the guest (private channel):\n" + pyjson.Str(p.Get("to_send"))
	}
	if pyjson.Truthy(p.Get("doc")) {
		l += "\n\n" + pyjson.Str(p.Get("doc"))
	} else if pyjson.Str(p.Get("state")) != "to_activate" {
		l += "\n(the code has been used or is no longer valid: --rearm " + pyjson.Str(p.Get("id")) + " creates a new one)"
	}
	return l
}

func (g *Operations) gateway(a A, _ *string) (Output, error) {
	base := "/api/v3/threads/" + a.s("thread") + "/gateways"
	duration := a.v("duration")
	switch {
	case a.s("create") != "":
		body := pyjson.O("name", a.v("create"))
		if duration != nil {
			body.Set("duration_h", duration)
		}
		if mode := a.s("mode"); mode != "" {
			body.Set("permissions", mode)
		}
		// the whole history, or since they entered (Agora's default, the
		// safest).
		body.Set("history", a.s("history") == "all")
		r, raw, err := g.sending("POST", base, body)
		if err != nil {
			return Output{}, err
		}
		// An agent session only files a proposal: no code exists until an
		// operator approves it.
		if pyjson.Str(r.Get("state")) == "pending_approval" {
			return Output{Text: "ok gateway proposed — waiting for operator approval (nothing to share yet)\n" + proposalLine(r), Raw: raw}, nil
		}
		return Output{Text: "ok gateway created — share through another channel (single use)\n" + withSend(r), Raw: raw}, nil
	case a.s("revoke") != "":
		r, raw, err := g.sending("POST", base+"/"+a.s("revoke")+"/revoke", nil)
		if err != nil {
			return Output{}, err
		}
		if pyjson.Str(r.Get("state")) == "pending_approval" {
			return Output{Text: "ok gateway revocation proposed — waiting for operator approval\n" + proposalLine(r), Raw: raw}, nil
		}
		return Output{Text: "ok revoked\n" + gatewayLine(r), Raw: raw}, nil
	case a.s("extend") != "":
		body := pyjson.New()
		if duration != nil {
			body.Set("duration_h", duration)
		}
		r, raw, err := g.sending("POST", base+"/"+a.s("extend")+"/extend", body)
		if err != nil {
			return Output{}, err
		}
		if pyjson.Str(r.Get("state")) == "pending_approval" {
			return Output{Text: "ok gateway extension proposed — waiting for operator approval\n" + proposalLine(r), Raw: raw}, nil
		}
		return Output{Text: "ok access extended (same code, same token)\n" + gatewayLine(r), Raw: raw}, nil
	case a.s("rearm") != "":
		body := pyjson.New()
		if duration != nil {
			body.Set("duration_h", duration)
		}
		if h := a.s("history"); h != "" {
			body.Set("history", h == "all" || h == "tout")
		}
		r, raw, err := g.sending("POST", base+"/"+a.s("rearm")+"/rearm", body)
		if err != nil {
			return Output{}, err
		}
		if pyjson.Str(r.Get("state")) == "pending_approval" {
			return Output{Text: "ok gateway rearm proposed — waiting for operator approval (nothing to share yet)\n" + proposalLine(r), Raw: raw}, nil
		}
		return Output{Text: "ok new code (previous access ends)\n" + withSend(r), Raw: raw}, nil
	}
	r, raw, err := g.get(base)
	if err != nil {
		return Output{}, err
	}
	ps := pyjson.List(r.Get("gateways"))
	if a.s("doc") != "" {
		for _, x := range ps {
			p := pyjson.Obj(x)
			if p != nil && pyjson.Str(p.Get("id")) == a.s("doc") {
				return Output{Text: withDoc(p), Raw: raw}, nil
			}
		}
		return Output{Text: "no gateway " + a.s("doc") + " in thread " + a.s("thread"), Raw: raw, Code: 1}, nil
	}
	if len(ps) == 0 {
		return Output{Text: "no gateway on thread " + a.s("thread") + " — create one: agora gateway " + a.s("thread") + " --create <name>", Raw: raw}, nil
	}
	lines := make([]string, 0, len(ps))
	for _, x := range ps {
		if p := pyjson.Obj(x); p != nil {
			lines = append(lines, gatewayLine(p))
		}
	}
	return Output{Text: strings.Join(lines, "\n") + "\n(message to send and full doc: --doc <n>)", Raw: raw}, nil
}
