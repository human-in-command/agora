// The "Réveil" line of the welcome and of `agora fiche`.
package delivery

import "agora/connector/internal/contract"

// saidMode: the permission mode told to the welcome of a session, kept for
// `agora fiche` (lost at the restart of the connector: the line stays
// silent).
type saidMode struct {
	mode       string
	fromLaunch bool
}

// SessionModeOf: the permission mode of the session's tool, if known — the
// one the hook shim saw (`permission_mode` of the hook, otherwise the
// command line of the ancestors), otherwise, for a session born from an
// action of the connector (`sig.Action`), that of the spawn: the machine's
// `tools.<outil>.permission` configuration, which the connector passed to
// the tool (connector/actions.go) as the tool receives it
// (contract.LaunchMode), with `fromLaunch` true. "" otherwise: never a
// guessed mode.
func (a *Welcome) SessionModeOf(sig contract.Signal) (mode string, fromLaunch bool) {
	if sig.Mode != "" {
		return sig.Mode, false
	}
	ml, ok := a.tool(sig.Tool).(contract.LaunchMode)
	if sig.Action > 0 && ok && a.LaunchPermission != nil {
		if m := ml.LaunchModeFor(a.LaunchPermission(sig.Tool)); m != "" {
			return m, true
		}
	}
	return "", false
}

// WakeupLines: contract.WelcomeContext — the "Réveil" line of session `sid`
// (delivered: according to what the tool receives at rest, PartialWakeup;
// not: `raison`), then that of its permissions if the mode is known. The
// mode is kept for `agora fiche` (WakeupOf).
func (a *Welcome) WakeupLines(sig contract.Signal, sid int64, wasDelivered bool, reason string) []string {
	mode, launched := a.SessionModeOf(sig)
	a.mu.Lock()
	if a.modes == nil {
		a.modes = map[int64]saidMode{}
	}
	a.modes[sid] = saidMode{mode, launched}
	a.mu.Unlock()
	return a.wakeupLines(sig.Tool, sig.Key, wasDelivered, reason, saidMode{mode, launched})
}

func (a *Welcome) wakeupLines(tool, key string, wasDelivered bool, reason string, m saidMode) []string {
	l := contract.NoWakeupLine(reason)
	if wasDelivered {
		l = contract.DeliveredWakeupLine(contract.IdleWakeup(a.tool(tool), key))
	}
	if p := contract.PermissionsLine(m.mode, m.fromLaunch); p != "" {
		return []string{l, p}
	}
	return []string{l}
}

// WakeupOf: the "Réveil" (and permissions) lines of session `sid` as the
// connector would say them now — `agora fiche` adds them to the welcome
// sheet, like the hook. Delivered: served by the deliverer at this instant.
func (a *Welcome) WakeupOf(sid int64) []string {
	a.mu.Lock()
	m := a.modes[sid]
	a.mu.Unlock()
	if a.Deliverer == nil {
		return a.wakeupLines("", "", false, CutDeliveryReason, m)
	}
	s := a.Deliverer.ServedOf(sid)
	if s == nil {
		return a.wakeupLines("", "", false, "the connector on this machine does not deliver this session", m)
	}
	return a.wakeupLines(s.Tool, s.Key, true, "", m)
}

// CutDeliveryReason: "livraison": false in the connector's
// configuration.
const CutDeliveryReason = "delivery disabled on this machine (\"livraison\": false in the connector configuration)"
