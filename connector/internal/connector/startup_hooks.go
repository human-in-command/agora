package connector

// The tools' hooks (contrat.Hooks) were only set at `agora installer` — a
// machine whose settings file for a tool was missing (ZCode on a Windows
// machine: no ~/.zcode/cli/config.json) or whose hooks were badly quoted
// declared no session, until the next installation by hand. The connector
// makes sure of it at its startup, hence after each update, and as soon as the
// owner confirms a tool (HookConfirmedTools).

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
	c.hooksMu.Lock()
	defer c.hooksMu.Unlock()
	c.hookedTools = c.confirmedTools()
	return c.repairHooks("repaired at startup", func(name string) bool { return c.ToolState(name) != "exclu" })
}

// HookConfirmedTools sets the hooks of the tools the owner confirmed since the
// last call (or RepairHooks): the sessions opened in them show without waiting
// for a restart. Called by Loop; does nothing unless HooksOnConfirm.
func (c *Connector) HookConfirmedTools() []string {
	if !c.HooksOnConfirm {
		return nil
	}
	c.hooksMu.Lock()
	defer c.hooksMu.Unlock()
	confirmed, before := c.confirmedTools(), c.hookedTools
	c.hookedTools = confirmed
	fresh := func(name string) bool { return confirmed[name] && !before[name] }
	for name := range confirmed {
		if fresh(name) {
			return c.repairHooks("set on confirmation", fresh)
		}
	}
	return nil
}

// confirmedTools: the tools the owner confirmed and that are on the machine.
func (c *Connector) confirmedTools() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]bool{}
	for name, st := range c.states {
		if st == "confirme" && c.installations[name] != nil {
			out[name] = true
		}
	}
	return out
}

// repairHooks: RepairHooks on the installed tools that `selected` keeps; `done`:
// what the log says of a tool whose hooks were written. hooksMu is held.
func (c *Connector) repairHooks(done string, selected func(name string) bool) []string {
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
		if !ok || installations[o.Name()] == nil || !selected(o.Name()) {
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
		lines = append(lines, fmt.Sprintf("hooks %s: %s; %s — %s", o.Name(), before, done, l))
	}
	return lines
}
