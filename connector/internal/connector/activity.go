// The activity and tokens of sessions (PUT /api/v3/connector/activity): read at the
// round of sessions, sent apart from the measurements, with their own
// sobriety.
package connector

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// SessionActivity: what the session is doing and has consumed. WithActivity
// false: the capability is not held (nothing to say); held but the tool
// cannot tell, State is "unknown".
type SessionActivity struct {
	SessionID    any
	WithActivity bool
	Activity     contract.Activity
	Tokens       *contract.Tokens
}

func (a *SessionActivity) empty() bool { return a == nil || (!a.WithActivity && a.Tokens == nil) }

// View: the sent form.
func (a *SessionActivity) View() *pyjson.Object {
	o := pyjson.O("session_id", a.SessionID)
	if a.WithActivity {
		act := pyjson.O("state", a.Activity.State)
		if a.Activity.Detail != "" {
			act.Set("detail", a.Activity.Detail)
		}
		if a.Activity.Since != "" {
			act.Set("since", a.Activity.Since)
		}
		// what the session is asking, when it is waiting for a permission
		// (the server turns it into the "For You" card).
		if a.Activity.PermissionTool != "" || a.Activity.PermissionDescription != "" {
			p := pyjson.O()
			if a.Activity.PermissionTool != "" {
				p.Set("tool", a.Activity.PermissionTool)
			}
			if a.Activity.PermissionDescription != "" {
				p.Set("description", a.Activity.PermissionDescription)
			}
			act.Set("permission", p)
		}
		o.Set("activity", act)
	}
	if t := a.Tokens; t != nil {
		tk := pyjson.O("input", t.Input, "output", t.Output, "cache_read", t.CacheRead, "cache_write", t.CacheWrite)
		if t.WithRequests {
			tk.Set("requests", t.Requests)
		}
		o.Set("tokens", tk)
	}
	return o
}

// ActivityToSend (pure): the activity is worth sending again. A change of
// activity leaves right away; changing tokens, at most every
// ActivityTokensS; otherwise nothing before RepeatS (the server thus knows
// the value is still true).
func ActivityToSend(before, fresh *SessionActivity, sinceS float64) bool {
	if fresh.empty() {
		return false
	}
	if before.empty() || sinceS >= RepeatS {
		return true
	}
	if before.WithActivity != fresh.WithActivity || before.Activity != fresh.Activity ||
		(before.Tokens == nil) != (fresh.Tokens == nil) {
		return true
	}
	if fresh.Tokens != nil && *fresh.Tokens != *before.Tokens {
		return sinceS >= ActivityTokensS
	}
	return false
}

// cut: the detail fits within the server's bound.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// readActivity: the activity and tokens of a session, according to the held
// capabilities. nil: neither.
func readActivity(o contract.Tool, s *contract.LocalSession, states map[string]contract.State, sid any) (a *SessionActivity, err error) {
	defer func() {
		if r := recover(); r != nil {
			a, err = nil, fmt.Errorf("%T", r)
		}
	}()
	out := &SessionActivity{SessionID: sid}
	if yes(states, CapActivity) {
		act, known, err := o.(contract.ReadsActivity).ReadActivity(s)
		if err != nil {
			return nil, err
		}
		if !known {
			act = contract.Activity{State: contract.ActivityUnknown}
		}
		act.Detail = cut(act.Detail, contract.MaxActivityDetail)
		act.PermissionTool = cut(act.PermissionTool, 60)
		act.PermissionDescription = cut(act.PermissionDescription, contract.MaxPermissionDescription)
		out.WithActivity, out.Activity = true, act
	}
	if yes(states, CapTokens) {
		t, err := o.(contract.ReadsTokens).ReadTokens(s)
		if err != nil {
			return nil, err
		}
		out.Tokens = t
	}
	if out.empty() {
		return nil, nil
	}
	return out, nil
}

type activitySend struct {
	a    *SessionActivity
	when time.Time
}

// sendActivities: the batch of activities worth saying, sent in one call.
// `ouvertes`: the sessions of the round (the others are forgotten).
func (c *Connector) sendActivities(readOnes []*SessionActivity, opened map[string]bool, now time.Time) error {
	if c.activities == nil {
		c.activities = map[string]activitySend{}
	}
	for k := range c.activities {
		if !opened[k] {
			delete(c.activities, k)
		}
	}
	if now.Before(c.silentActivity) {
		return nil
	}
	var batch []*SessionActivity
	for _, a := range readOnes {
		k := pyjson.Str(a.SessionID)
		e, ok := c.activities[k]
		since := RepeatS
		if ok {
			since = now.Sub(e.when).Seconds()
		}
		if ActivityToSend(e.a, a, since) {
			batch = append(batch, a)
		}
	}
	if len(batch) == 0 {
		return nil
	}
	views := make([]any, len(batch))
	for i, a := range batch {
		views[i] = a.View()
	}
	r, err := c.call("PUT", "/api/v3/connector/activity", pyjson.O("sessions", views))
	if err != nil {
		if ok, code := isAgora(err); ok && code == 404 {
			c.silentActivity = now.Add(SilentActivityS)
			c.Journal("activity: route missing on Agora, muted for 10 min")
			return nil
		}
		return err
	}
	refusal := map[string]*pyjson.Object{}
	for _, x := range pyjson.List(pyjson.Obj(r).Get("sessions")) {
		xo := pyjson.Obj(x)
		if xo != nil && !pyjson.Truthy(xo.Get("taken")) {
			refusal[pyjson.Str(xo.Get("session_id"))] = xo
		}
	}
	// A refusal is not retried at each round: at the next change, or after
	// RepeatS, like a send.
	for _, a := range batch {
		k := pyjson.Str(a.SessionID)
		if x, ok := refusal[k]; ok {
			c.Journal(fmt.Sprintf("activity for session %s refused: %s (%s)", k, pyjson.Str(x.Get("code")), pyjson.Str(x.Get("reason"))))
		}
		c.activities[k] = activitySend{a, now}
	}
	return nil
}
