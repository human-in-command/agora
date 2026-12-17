package connector

// What the SERVICE knows about its tools — its PATH is not the terminal's
// (in a beta test: `odea etat` said nothing about the tools, only the
// service log proved Claude was confirmed). Served by the `tools` signal of
// the local socket; read by `odea etat` (with the gaps with the terminal)
// and by the final check of `odea installer` (spawn / terminate: yes or no,
// why, what to do).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
	"agora/shared/apiv3"
	"agora/shared/toolcompat"
)

// ToolSignal: the name of the local socket signal.
const ToolSignal = contract.SignalTools

func capabilityView(e contract.State) *pyjson.Object {
	switch x := e.(type) {
	case contract.Yes:
		return pyjson.O("yes", true, "kind", "yes")
	case contract.No:
		kind := string(apiv3.NormalizeCapabilityAbsenceKind(string(x.Kind)))
		if kind == "" {
			kind = string(apiv3.CapabilityUnsupported)
		}
		return pyjson.O("yes", false, "kind", kind, "reason", x.Reason)
	}
	return pyjson.O("yes", false, "kind", string(apiv3.CapabilityUnsupported), "reason", "capability not supported by the tool")
}

// ToolsView: one object per installed or chosen tool.
func (c *Connector) ToolsView() []any {
	out := []any{}
	for _, o := range c.Tools {
		n := o.Name()
		c.mu.Lock()
		inst, currentState := c.installations[n], c.states[n]
		c.mu.Unlock()
		if currentState == "" {
			currentState = "detecte"
		}
		if inst == nil && currentState == "detecte" {
			continue
		}
		var bin, ver, exe, compat any
		if inst != nil {
			bin, ver = textOrNone(inst.Binary), textOrNone(inst.Version)
			if cv := compatibilityView(o, inst); cv != nil {
				compat = cv
			}
		}
		if e, ok := o.(contract.ExecutableName); ok {
			exe = e.ExecutableName()
		}
		caps := c.InstallationCapabilities(n)
		_, canLaunch := o.(contract.Launches)
		out = append(out, pyjson.O("tool", n, "executable", exe, "state", words.Wire(words.Inventory, currentState), "installed", inst != nil,
			"can_launch", canLaunch,
			"binary", bin, "configured_binary", textOrNone(ConfiguredBinary(c.Conf, n)), "version", ver,
			"compatibility", compat,
			"launch", capabilityView(caps[CapLaunch]), "terminate", capabilityView(caps[CapTerminate])))
	}
	return out
}

// DecisionSentence: what a person reads for an owner's tool-decision reason.
// The code is for machines (Odea reads it on the wire); a person or an agent
// reading the terminal gets the sentence (#971).
func DecisionSentence(reason string) string {
	switch reason {
	case ToConfirm:
		return "tool detected, waiting for its owner's confirmation in Odea's Machines view"
	case IsExcluded:
		return "tool excluded by its owner in Odea's Machines view"
	}
	return reason
}

// action: what to do, depending on the reason of a missing capability.
func action(tool, reason string) string {
	switch {
	case strings.Contains(reason, "not found") || strings.Contains(reason, "introuvable"):
		return fmt.Sprintf("odea install --review (writes the path), or tools.%s.binary in ~/.odea/config.json, then restart the service", tool)
	case reason == ToConfirm:
		return fmt.Sprintf("Odea's Machines view: only the owner can confirm %s (Use button)", tool)
	case reason == IsExcluded:
		return fmt.Sprintf("Odea's Machines view: only the owner can include %s again (Use button)", tool)
	}
	return ""
}

func capabilityLine(name string, v *pyjson.Object, tool string) string {
	if pyjson.Truthy(v.Get("yes")) {
		return name + ": yes"
	}
	r := pyjson.Str(v.Get("reason"))
	l := name + ": no — " + DecisionSentence(r)
	if g := action(tool, r); g != "" {
		l += " → " + g
	}
	return l
}

// ToolLines: `odea status`. `terminal(exe)`: what the PATH of this
// terminal finds ("": nothing), to tell the gap with the service.
func ToolLines(view []any, terminal func(exe string) string) []string {
	if len(view) == 0 {
		return []string{"tools: no tool detected by the service"}
	}
	var out []string
	for _, x := range view {
		o := pyjson.Obj(x)
		tool := pyjson.Str(o.Get("tool"))
		head := tool
		if v := o.Get("version"); pyjson.Truthy(v) {
			head += " " + pyjson.Str(v)
		}
		head += " (" + pyjson.Str(words.Wire(words.Inventory, o.Get("state"))) + ")"
		bin := ""
		if v := o.Get("binary"); pyjson.Truthy(v) {
			bin = pyjson.Str(v)
		}
		if bin == "" {
			head += ": binary not found by the service"
		} else {
			head += ": " + bin
			if pyjson.Str(o.Get("configured_binary")) == bin {
				head += " (config.json)"
			}
		}
		out = append(out, "tool "+head)
		launch, finish := pyjson.Obj(o.Get("launch")), pyjson.Obj(o.Get("terminate"))
		if pyjson.Truthy(launch.Get("yes")) && pyjson.Truthy(finish.Get("yes")) {
			out = append(out, "  spawn: yes · terminate: yes")
		} else {
			out = append(out, "  "+capabilityLine("spawn", launch, tool), "  "+capabilityLine("terminate", finish, tool))
		}
		if comp := pyjson.Obj(o.Get("compatibility")); comp != nil {
			ver := ""
			if v := o.Get("version"); pyjson.Truthy(v) {
				ver = pyjson.Str(v)
			}
			if warn := compatibilityWarning(comp, ver); warn != "" {
				out = append(out, "  "+warn)
			}
		}
		if exe := pyjson.Str(o.Get("executable")); exe != "" && o.Get("executable") != nil && terminal != nil {
			if t := terminal(exe); t != "" && t != bin {
				what := "the service does not"
				if bin != "" {
					what = "the service uses " + bin
				}
				out = append(out, fmt.Sprintf("  mismatch: this terminal finds %s at %s, %s → odea install --review (writes the path), or tools.%s.binary in ~/.odea/config.json", exe, t, what, tool))
			}
		}
	}
	return out
}

// compatibilityWarning formats a non-blocking warning line for `odea state`
// when an installed tool version falls outside its adapter's tested SemVer
// range or cannot be parsed against it. Returns "" when supported or when no
// range is declared.
func compatibilityWarning(comp *pyjson.Object, version string) string {
	var status toolcompat.Status
	if v := comp.Get("status"); pyjson.Truthy(v) {
		status = toolcompat.Status(pyjson.Str(v))
	}
	bounds := formatTestedRange(pyjson.Obj(comp.Get("tested_range")))
	if bounds == "" {
		return ""
	}
	switch status {
	case toolcompat.StatusBelowMin:
		return fmt.Sprintf("warning: version %s is below tested range (%s) — execution is not blocked", version, bounds)
	case toolcompat.StatusAboveMax:
		return fmt.Sprintf("warning: version %s is above tested range (%s) — execution is not blocked", version, bounds)
	case toolcompat.StatusUnknown:
		if version == "" {
			return ""
		}
		return fmt.Sprintf("warning: version %q compatibility is unknown (tested %s)", version, bounds)
	default:
		return ""
	}
}

func formatTestedRange(r *pyjson.Object) string {
	if r == nil {
		return ""
	}
	var minV, maxV string
	if v := r.Get("min"); pyjson.Truthy(v) {
		minV = pyjson.Str(v)
	}
	if v := r.Get("max"); pyjson.Truthy(v) {
		maxV = pyjson.Str(v)
	}
	switch {
	case minV != "" && maxV != "":
		return minV + ".." + maxV
	case minV != "":
		return ">=" + minV
	case maxV != "":
		return "<=" + maxV
	default:
		return ""
	}
}

// VerifyCapabilities: the final check of the installation, for the selected
// tools: true if each one spawns and terminates; one line per tool (with the
// reason and the action when that is not the case).
func VerifyCapabilities(view []any, retained map[string]bool) (bool, []string) {
	seenSet := map[string]*pyjson.Object{}
	for _, x := range view {
		o := pyjson.Obj(x)
		seenSet[pyjson.Str(o.Get("tool"))] = o
	}
	var names []string
	for n := range retained {
		if retained[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	ok := true
	var out []string
	for _, n := range names {
		o := seenSet[n]
		if o == nil {
			ok = false
			out = append(out, n+": not seen by the service (re-run odea install, then odea status)")
			continue
		}
		if o.Has("can_launch") && !pyjson.Truthy(o.Get("can_launch")) {
			out = append(out, n+": observation only (does not spawn remotely)")
			continue
		}
		launch, finish := pyjson.Obj(o.Get("launch")), pyjson.Obj(o.Get("terminate"))
		lo, to := pyjson.Truthy(launch.Get("yes")), pyjson.Truthy(finish.Get("yes"))
		if lo && to {
			out = append(out, n+": spawn yes, terminate yes")
			continue
		}
		ok = false
		l := n + ":"
		for _, c := range []struct {
			name string
			v    *pyjson.Object
			yes  bool
		}{{"spawn", launch, lo}, {"terminate", finish, to}} {
			if c.yes {
				l += " " + c.name + " yes;"
				continue
			}
			r := pyjson.Str(c.v.Get("reason"))
			l += " " + c.name + " no (" + DecisionSentence(r) + ")"
			if g := action(n, r); g != "" && c.name == "spawn" {
				l += " → " + g
			}
			l += ";"
		}
		out = append(out, strings.TrimSuffix(l, ";"))
	}
	return ok, out
}

// ViewFromResponse: the view of the tools as the local socket returns it
// (JSON decoded into basic types), read back as ordered objects.
func ViewFromResponse(v any) []any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	l, err := pyjson.Load(b)
	if err != nil {
		return nil
	}
	return pyjson.List(l)
}
