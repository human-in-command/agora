package codex

// The state of a session read from the daemon: the turn in progress
// (agora/session.busy.read) and the activity (agora/session.activity.read) —
// `active` is working, or waiting for the human when the daemon sets
// waitingOnApproval (the requested command comes from the PermissionRequest hook)
// or waitingOnUserInput; `idle` is doing nothing. Without a joined daemon:
// unknown.

import (
	"time"

	"agora/connector/internal/contract"
)

// ReadTurnStateCondition: contract.ReadsTurnState.
func (c *Codex) ReadTurnStateCondition(*contract.LocalSession) string { return c.daemonCondition() }

// ReadActivityCondition: contract.ReadsActivity.
func (c *Codex) ReadActivityCondition(*contract.LocalSession) string { return c.daemonCondition() }

// daemonCondition: "" when the daemon is joined (or not tried yet: the read will
// say).
func (c *Codex) daemonCondition() string {
	d := c.daemonIfStarted()
	if d == nil {
		return ""
	}
	if ready, _, reason := d.State(); !ready {
		return "Codex daemon unreachable (" + contract.Truncate(reason, 150) + ")"
	}
	return ""
}

// status: the thread's status in the daemon; known is false without a daemon.
func (c *Codex) status(s *contract.LocalSession) (ThreadStatus, time.Time, bool) {
	if s == nil {
		return ThreadStatus{}, time.Time{}, false
	}
	d := c.Daemon()
	if ready, _, _ := d.State(); !ready {
		return ThreadStatus{}, time.Time{}, false
	}
	st, since, err := d.Status(s.Key)
	if err != nil {
		return ThreadStatus{}, time.Time{}, false
	}
	return st, since, true
}

// ReadTurnState: contract.ReadsTurnState.
func (c *Codex) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	st, _, ok := c.status(s)
	if !ok {
		return false, false, nil
	}
	switch st.Type {
	case ActiveStatus:
		return true, true, nil
	case IdleStatus, ErrorStatus:
		return false, true, nil
	}
	return false, false, nil
}

// ReadActivity: contract.ReadsActivity.
func (c *Codex) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	st, since, ok := c.status(s)
	if !ok {
		return contract.Activity{State: contract.ActivityUnknown}, false, nil
	}
	a := contract.Activity{}
	if !since.IsZero() {
		a.Since = since.UTC().Format(time.RFC3339)
	}
	switch st.Type {
	case ActiveStatus:
		if waits, what := st.Waits(); waits {
			a.State, a.Detail = contract.ActivityWaiting, what
			if what == "permission" {
				if p := readPermission(c.mailboxes, s.Key); p != nil {
					a.PermissionTool = contract.Truncate(p.Tool, 60)
					a.PermissionDescription = contract.Truncate(p.Description, contract.MaxPermissionDescription)
				}
			}
			return a, true, nil
		}
		a.State = contract.ActivityWorking
	case IdleStatus:
		a.State = contract.ActivityIdle
	case ErrorStatus:
		a.State, a.Detail = contract.ActivityIdle, "error"
	default:
		return contract.Activity{State: contract.ActivityUnknown}, false, nil
	}
	return a, true, nil
}
