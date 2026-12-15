package connector

// agora/session.terminate for a session this machine did not spawn —
// contract in Odea's README (spawn and terminate section, termination
// outside spawn): `parameters` = {mode: "outside_launch", via: key|pid,
// tool, session_id, code, session_key, pid, cwd}.

import (
	"math"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// ModeOutsideLaunch: the mode of a termination outside spawn, as written in
// the report (an opaque field of the result, unlike `parameters.mode`).
const ModeOutsideLaunch = "hors_lancement"

// EndFromParameters: the action's parameters, typed (zero: absent, null or
// malformed).
func EndFromParameters(p *pyjson.Object) contract.EndOutsideLaunch {
	f := contract.EndOutsideLaunch{}
	f.By, _ = words.Local(words.EndKey, p.Get("via")).(string)
	f.SessionKey, _ = p.Get("session_key").(string)
	f.Cwd, _ = p.Get("cwd").(string)
	f.Code, _ = p.Get("code").(string)
	if n, ok := pyjson.IntValue(p.Get("pid")); ok && n > 0 && n <= math.MaxInt32 {
		f.PID = n
	}
	if n, ok := pyjson.Int(p.Get("session_id")); ok {
		f.SessionID = n
	}
	return f
}

// terminateOutsideLaunch: the mode must be declared (`modes` of the
// agora/session.terminate entry, already "oui") and the tool must support
// it; then the tool checks and stops. Done: the delivery of the session is
// dropped.
func (c *Connector) terminateOutsideLaunch(a, p *pyjson.Object, name string, o contract.Tool, e contract.Yes) (*pyjson.Object, error) {
	f := EndFromParameters(p)
	if f.By != contract.ModeKey && f.By != contract.ModePID {
		return result("rejected", "unlaunched termination: unknown \"via\" ("+pyjson.Str(p.Get("via"))+")"), nil
	}
	t, ok := o.(contract.TerminatesOutsideLaunch)
	if !ok || !e.HasMode(f.By) {
		return result("rejected", "this machine cannot locate a session not spawned via "+f.By+
			" (sub-capability not declared for "+name+")"), nil
	}
	// the last usage reading of the session goes to Odea before the process
	// is stopped (#675), like the terminate of a spawned session.
	if key, sid, ok := flushTarget(p); ok {
		c.FlushSessionUsage(name, key, sid)
	}
	rendered, err := t.TerminateOutsideLaunch(f)
	if err != nil {
		if res, ok := errorStatus(err); ok {
			return res, nil
		}
		if contract.IsNotSupported(err) {
			return result("rejected", err.Error()), nil
		}
		return nil, err
	}
	if c.AfterTerminate != nil && rendered.Key != "" {
		c.AfterTerminate(name, rendered.Key, "fin rendue par l'action "+pyjson.Str(a.Get("id")))
	}
	res := result("done", rendered.Detail)
	d := pyjson.O("mode", ModeOutsideLaunch, "par", f.By)
	if rendered.Key != "" {
		d.Set("session_key", rendered.Key)
	}
	res.Set("data", d)
	return res, nil
}
