// The summary of the installation, and the repair.
package installation

import (
	"fmt"

	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
	"agora/connector/internal/version"
)

// report: the state of the pointers.
func (in *installation) report(av *Progress) {
	av.Report(version.Text())
	av.Report("machine: " + in.name + " (" + in.url + ")")
	for _, l := range PointersState(in.c, in.o.Computer) {
		av.Report(l)
	}
}

// PointersState: one line per pointer, checked.
func PointersState(c state.Paths, m contract.Machine) []string {
	var out []string
	if m.ACLProtection() {
		if p := machine.ProtectedFolder(c.Folder); p != "" {
			out = append(out, "folder: "+p+" (agora install fixes it)")
		} else {
			out = append(out, "folder: user-only ACL")
		}
	}
	out = append(out, LocalService(m).State())
	for _, o := range theTools(m) {
		h, ok := o.(contract.Hooks)
		if !ok {
			continue
		}
		linkState, err := h.Verify()
		if err != nil {
			linkState = fmt.Sprintf("%v", err)
		}
		out = append(out, "hooks "+o.ShortName()+": "+linkState)
	}
	out = append(out, CLIPermissionStateLine())
	if v := VerifyLink(m, c.Binary); v == "" {
		out = append(out, "link: in place ("+LinkLocation(m)+")")
	} else {
		out = append(out, "link: "+v)
	}
	return out
}

// repair: the pass without a page of an already installed machine: the
// binary, the hooks of the tools not excluded in Agora, the link and the
// service, checked and put back if needed (with backup).
func (in *installation) repair() int {
	in.say("Machine %s already installed: checking pointers (agora install --review to reopen the page).", in.name)
	av := &Progress{Output: in.o.Output}
	av.Start("Folder ~/.agora")
	fresh, err := in.setUpFolder()
	if err != nil {
		av.Fail(err)
		return Refusal
	}
	if fresh {
		av.Row("binary updated: " + in.c.Binary)
	}
	av.Succeed()
	retained := map[string]bool{}
	conf := in.localConf()
	cn := connector.New(conf, "", in.o.Computer, silent)
	cn.Detect()
	for name, i := range cn.Installations() {
		if i != nil && connector.ChosenState(in.choices, "outils", name) != "exclu" {
			retained[name] = true
		}
	}
	av.Start("Tool hooks")
	if err := in.installHooks(retained, av); err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Succeed()
	av.Start("cursor-agent permission")
	line, fatal := permissionFollowUp(in.setCLIPermission(retained))
	if fatal != nil {
		av.Fail(fatal)
		return Refusal
	}
	if line != "" {
		av.Row(line)
	}
	av.Succeed()
	av.Start("PATH link")
	l, err := SetLink(in.o.Computer, in.c.Binary)
	if err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Row(l)
	av.Succeed()
	in.removeSkill(av)
	in.removeMinimalSkill(av)
	av.Start("Machine service")
	if err := in.setUpService(av, fresh); err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Succeed()
	in.verify(retained, av)
	// The repair cleans nothing without consent; it only says what it sees.
	in.legacy = in.legacyEnv()
	if a := DetectLegacyInstall(in.legacy); len(a.Items) > 0 {
		av.Report(fmt.Sprintf("previous Agora installation detected (%d item(s)): run agora install --review to inspect and clean it", len(a.Items)))
	}
	in.report(av)
	return OK
}
