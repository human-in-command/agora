// The connection state of the machine's tools, said to Agora at each
// heartbeat (PUT /api/v3/connector/tool-connections) — no longer with the accounts every
// 10 min, as the reason of an unreadable quota (one night: 3 h 35 of
// breakdown without anything showing it). Agora turns it into a "For You"
// card for the machine's owner and says "injoignable" in the pulse of the
// sessions of the cut tool.
//
// The heartbeat reads again each tool that holds contract.Connection; the push
// leaves when the state changes, and otherwise every ConnectionsReminderS
// (Agora restarted, a lost push). An Agora from before this route (404 or
// 405): one log line, a new try every ConnectionsAgeS.
package connector

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// The paces (variables: trials shorten them).
var (
	ConnectionsS         = 20 * time.Second // the heartbeat (the deliverer's)
	ConnectionsReminderS = 5 * time.Minute
	ConnectionsAgeS      = 30 * time.Minute
)

func dateOrNone(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// ConnectionsView: the connection state of each served tool that can tell it,
// in the sent form.
func (c *Connector) ConnectionsView() []any {
	servedTools := map[string]bool{}
	for _, n := range c.ServedTools() {
		servedTools[n] = true
	}
	out := []any{}
	outage := false
	defer func() { c.reconnectableOutage.Store(outage) }()
	for _, o := range c.Tools {
		cx, ok := o.(contract.Connection)
		if !ok || !servedTools[o.Name()] {
			continue
		}
		e := readConnection(cx)
		x := pyjson.O("tool", o.Name(), "state", e.State, "since", dateOrNone(e.Since),
			"expires_on", dateOrNone(e.ExpiresAt))
		// the tool can redo its login from the card.
		if _, ok := o.(contract.Reconnection); ok {
			x.Set("reconnect", true)
			outage = outage || e.State == contract.Disconnected
		}
		if e.Reason != "" {
			x.Set("reason", contract.Prefix(e.Reason, 300))
		}
		if e.Source != "" {
			x.Set("source", contract.Prefix(e.Source, 200))
		}
		if e.Pending >= 0 {
			x.Set("pending", e.Pending)
		}
		out = append(out, x)
	}
	return out
}

// readConnection: the state said by the tool; a panic counts as "unknown".
func readConnection(cx contract.Connection) (e contract.ConnectionState) {
	defer func() {
		if r := recover(); r != nil {
			e = contract.ConnectionState{State: contract.Unknown, Reason: fmt.Sprintf("read panicked (%T)", r), Pending: -1}
		}
	}()
	return cx.Connection()
}

// reconnectedTools (pure): the tools whose state went from "disconnected" to "connected"
// between two readings.
func reconnectedTools(before map[string]string, view []any) []string {
	var out []string
	for _, x := range view {
		o := pyjson.Obj(x)
		if o == nil {
			continue
		}
		tool, _ := o.Get("tool").(string)
		state, _ := o.Get("state").(string)
		if tool != "" && state == contract.Connected && before[tool] == contract.Disconnected {
			out = append(out, tool)
		}
	}
	return out
}

// connectionStates: tool -> state of a view.
func connectionStates(view []any) map[string]string {
	out := map[string]string{}
	for _, x := range view {
		if o := pyjson.Obj(x); o != nil {
			tool, _ := o.Get("tool").(string)
			state, _ := o.Get("state").(string)
			out[tool] = state
		}
	}
	return out
}

// refreshModelsOf: the tools that came back forget their model list read while they were
// cut, and Agora is told the new one at once (the declaration otherwise comes every hour).
func (c *Connector) refreshModelsOf(tools []string) {
	refreshed := false
	for _, o := range c.Tools {
		for _, name := range tools {
			if r, ok := o.(contract.ModelsRefresher); ok && o.Name() == name {
				r.RefreshModels()
				refreshed = true
			}
		}
	}
	if refreshed {
		if err := c.Declare(); err != nil {
			c.Journal("models: declaration after a reconnection: " + err.Error())
		}
	}
}

// connectionsSignature: what, when changed, makes the push leave.
func connectionsSignature(view []any) string {
	b, _ := json.Marshal(view)
	return string(b)
}

// missingRoute: Agora does not know the route yet (older server).
func missingRoute(err error) bool {
	var r *api.Refusal
	return errors.As(err, &r) && (r.Code == 404 || r.Code == 405)
}

// ConnectionsLoop: the heartbeat of the connection state.
func (c *Connector) ConnectionsLoop() {
	var said string
	var saidAt, agedAt time.Time
	inError := false
	before := map[string]string{}
	for {
		view := c.ConnectionsView()
		c.refreshModelsOf(reconnectedTools(before, view))
		before = connectionStates(view)
		sig := connectionsSignature(view)
		now := time.Now()
		ready := agedAt.IsZero() || now.Sub(agedAt) >= ConnectionsAgeS
		if len(view) > 0 && ready && (sig != said || now.Sub(saidAt) >= ConnectionsReminderS) {
			_, err := c.call("PUT", "/api/v3/connector/tool-connections", pyjson.O("tool_connections", view))
			switch {
			case err == nil:
				said, saidAt, agedAt = sig, now, time.Time{}
				if inError {
					c.Journal("connections: restored")
				}
				inError = false
			case missingRoute(err):
				if agedAt.IsZero() {
					c.Journal("connections: Agora does not yet support PUT /api/v3/connector/tool-connections; retrying in " +
						ConnectionsAgeS.String())
				}
				agedAt = now
			default:
				if !inError {
					c.Journal("connections: " + err.Error())
				}
				inError = true
			}
		}
		time.Sleep(ConnectionsS)
	}
}
