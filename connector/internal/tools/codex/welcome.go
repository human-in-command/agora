package codex

// The welcome of a Codex session, composed by the adapter
// (contract.CustomWelcome): the generic welcome requires Claude Code's
// messaging socket to deliver; a Codex session is served through the daemon, with
// nothing in its environment. The hook shim has already filtered (AGORA_OFF,
// unsubscribe); the service has checked that the signal's pid (the daemon, or the
// TUI) is indeed in the hook shim's ancestry, and that it is a Codex.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// WelcomeCap: contract.WelcomeCap — the SessionStart hook carries
// additionalContextLimit = 5,000 tokens (hooks.go): beyond it, Codex only gives
// the model a preview. 16,000 characters stay below.
func (*Codex) WelcomeCap() (int, int) { return 16000, 0 }

// readyWait: a daemon just started has this long to be joined before the
// "Réveil" line is written.
const readyWait = 3 * time.Second

// AwaitReady: waits until the daemon is joined, `timeout` at most. A client not
// joined yet is woken first: it may be held in its backoff while the daemon is
// back (the session that asks runs through it).
func (d *Daemon) AwaitReady(timeout time.Duration) bool {
	if ready, _, _ := d.State(); !ready {
		d.Wake()
	}
	end := time.Now().Add(timeout)
	for {
		if ready, _, _ := d.State(); ready {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func refusalText(rf *api.Refusal) string {
	if rf == nil {
		return "refusal"
	}
	return strings.TrimSpace(rf.ErrorName + ": " + strings.TrimSpace(rf.Why()) + " " + strings.TrimSpace(rf.WhatToDo()))
}

// StartWelcome: contract.CustomWelcome.
func (c *Codex) StartWelcome(a contract.WelcomeContext, sig contract.Signal, peerPID int, aPID bool, _ bool) contract.RenderedWelcome {
	quietTime := func(l string) contract.RenderedWelcome {
		return contract.RenderedWelcome{Output: "Agora — " + l + " The session continues without Agora."}
	}
	repo := machine.EffectiveRepository(sig.Cwd, sig.Repository, a.RootOf)
	r, err := a.Declare(sig, repo)
	if err != nil {
		var rf *api.Refusal
		if errors.As(err, &rf) {
			return quietTime(fmt.Sprintf("declaration refused by %s (%s).", a.AgoraAddress(), refusalText(rf)))
		}
		return quietTime(fmt.Sprintf("unreachable (%s: %s).", a.AgoraAddress(), err))
	}
	ro := pyjson.Obj(r)
	if ro == nil {
		ro = pyjson.New()
	}
	sid, ok := pyjson.Int(ro.Get("session_id"))
	if _, b := ro.Get("session_id").(bool); !ok || b || sid <= 0 {
		return quietTime(fmt.Sprintf("unexpected response from %s on declaration.", a.AgoraAddress()))
	}
	ident := pyjson.Obj(pyjson.Or(ro.Get("identity"), pyjson.New()))
	code, role := pyjson.Str(pyjson.Or(ro.Get("code"), "")), pyjson.Str(pyjson.Or(ro.Get("role"), ""))
	name := pyjson.Str(pyjson.Or(ident.Get("name"), ""))
	identity := a.IdentityLine(ident, sid, code, role)

	var sheet string
	received := false
	if r, err := a.Do("GET", a.WelcomeSheetPath(sid, sig.Source), nil, 10*time.Second, sid); err == nil {
		sheet = strings.TrimRight(pyjson.Str(pyjson.Or(pyjson.Obj(pyjson.Or(r, pyjson.New())).Get("text"), "")), "\n")
		received = sheet != ""
	} else {
		var rf *api.Refusal
		if errors.As(err, &rf) {
			sheet = fmt.Sprintf("welcome sheet refused (%s).", refusalText(rf))
		} else {
			sheet = fmt.Sprintf("welcome sheet unreachable (%v).", err)
		}
	}
	var before []string
	if !received {
		before = []string{identity}
	}

	// Delivery: handed to the deliverer (Codex daemon). The daemon has a few
	// seconds to be joined, so that the "Wake-up" line tells the truth.
	c.Daemon().AwaitReady(readyWait)
	var lines []string
	served := false
	deliverer := a.DelivererOf()
	switch {
	case name == "":
		lines = a.WakeupLines(sig, sid, false, "identity name not returned by Agora")
	case deliverer == nil:
		lines = a.WakeupLines(sig, sid, false, "delivery disabled on this machine")
	default:
		s, err := a.ValidateSignal(contract.Signal{Tool: Tool, SessionID: sid, WithSessionID: true, Key: sig.Key,
			PID: sig.PID, WithPID: sig.WithPID, Name: name, Repository: repo, Cwd: sig.Cwd, Access: "commande"})
		if err == nil {
			_, err = deliverer.ServeSignal(s, peerPID, aPID, false)
		}
		var rl *local.DeliveryRefusal
		switch {
		case err == nil:
			served = true
			lines = a.WakeupLines(sig, sid, true, "")
		case errors.As(err, &rl):
			a.Record(fmt.Sprintf("session %d not delivered: %s (%s)", sid, rl.Code, rl.Why))
			lines = a.WakeupLines(sig, sid, false, "connector refused ("+rl.Code+")")
		default:
			a.Record(fmt.Sprintf("session %d not delivered: %v", sid, err))
			lines = a.WakeupLines(sig, sid, false, "connector refused")
		}
	}
	output, short := a.BoundWelcome(Tool, sig.Source, sid, identity, before, sheet, lines)
	return contract.RenderedWelcome{Output: output, SessionID: sid, WithSessionID: true, Served: served, Short: short}
}
