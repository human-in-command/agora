package connector

// The tools' hooks (contrat.Hooks) were only set at `agora installer` — a
// machine whose settings file for a tool was missing (ZCode on a Windows
// machine: no ~/.zcode/cli/config.json) or whose hooks were badly quoted
// declared no session, until the next installation by hand. The connector
// makes sure of it at its startup, hence after each update.

import (
	"fmt"

	"agora/connector/internal/contract"
	"agora/connector/internal/incidents"
	"agora/connector/internal/state"
)

// RepairHooks sets the hooks of the selected tools where they are missing
// or incomplete (or quoted differently from today), the way a rerun of
// `agora installer` does (bilan.go, reparer): backup of the file before any
// write, foreign hooks untouched (hooks.Merge). Selected: the tool is
// detected on the machine and not excluded in Agora's choices — an unticked
// tool is neither set again nor removed here (removal stays with
// installation). To be called once the choices are read (ReadConfig)
// and the tool detected. Returns one log line per repaired or failed tool;
// nothing if everything is in place.
func (c *Connector) RepairHooks() []string {
	var lines []string
	var join []contract.Joins
	defer func() {
		// The repaired hooks first: joining sees their fingerprint of today.
		for _, r := range join {
			r.Join()
		}
	}()
	installations := c.Installations()
	for _, o := range c.Tools {
		h, ok := o.(contract.Hooks)
		if !ok || installations[o.Name()] == nil || c.ToolState(o.Name()) == "exclu" {
			continue
		}
		if r, ok := o.(contract.Joins); ok {
			join = append(join, r)
		}
		before, err := h.Verify()
		if err != nil {
			msg := fmt.Sprintf("hooks %s: verification failed (%v)", o.Name(), err)
			lines = append(lines, msg)
			incidents.Report(incidents.Incident{
				Kind:     incidents.KindHookFailure,
				Severity: incidents.SeverityError,
				Tool:     o.Name(),
				Message:  msg,
			})
			continue
		}
		if before == "in place" {
			continue
		}
		ch, err := state.Here()
		if err != nil {
			msg := fmt.Sprintf("hooks %s: machine binary not found (%v)", o.Name(), err)
			lines = append(lines, msg)
			incidents.Report(incidents.Incident{
				Kind:     incidents.KindHookFailure,
				Severity: incidents.SeverityError,
				Tool:     o.Name(),
				Message:  msg,
			})
			continue
		}
		l, err := h.Install(ch.Binary)
		if err != nil {
			msg := fmt.Sprintf("hooks %s: %s, repair failed (%v)", o.Name(), before, err)
			lines = append(lines, msg)
			incidents.Report(incidents.Incident{
				Kind:     incidents.KindHookFailure,
				Severity: incidents.SeverityError,
				Tool:     o.Name(),
				Message:  msg,
			})
			continue
		}
		lines = append(lines, fmt.Sprintf("hooks %s: %s; repaired at startup — %s", o.Name(), before, l))
	}
	return lines
}
