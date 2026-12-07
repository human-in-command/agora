// Applying the choices: folder, configuration, hooks, service.
package installation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/update"
)

func (in *installation) apply(d *Detection, dc Decisions, av *Progress) {
	code := in.applySteps(d, dc, av)
	av.Finish(code)
}

func (in *installation) applySteps(d *Detection, dc Decisions, av *Progress) int {
	for _, l := range Summarize(d, dc) {
		av.Report("choice: " + l)
	}

	av.Start("Folder ~/.agora")
	fresh, err := in.setUpFolder()
	if err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Row(in.c.Binary)
	av.Succeed()

	// The old installation, only what the user ticked — before enrollment
	// (an old token of this name is revoked first).
	if dc.CleanupRequested(d) {
		av.Start("Previous installation")
		for _, l := range CleanLegacyInstall(in.legacy, d.legacy, dc.CheckedLegacy(d)) {
			av.Row(l)
		}
		av.Succeed()
	}

	av.Start("Enrollment")
	if in.token != "" {
		av.Skip("already enrolled: " + in.name)
		if !machine.Exists(in.c.ExistingToken()) {
			if err := WriteToken(in.c.Token, in.token, false); err != nil {
				av.Fail(err)
				return Refusal
			}
		}
	} else {
		var tok, name, pubKey string
		var err error
		switch {
		case dc.Replace:
			// Replacing an existing machine is validated in Agora, by the
			// administrator: a short code, approved with "Replace machine X"
			// (its token is then revoked).
			av.Row(fmt.Sprintf("Replace machine %s: confirm in Agora (Enrollments view, \"Replace machine %s\"). Its current token will be revoked when the new one is issued.", dc.MachineName, dc.MachineName))
			tok, name, pubKey, err = EnrollShortCode(in.url, dc.MachineName, in.account(), av.Row)
		case in.o.Code != "":
			tok, name, pubKey, err = ExchangeCode(in.url, in.o.Code, dc.MachineName)
			if r := (enrollmentRefusal{}); errors.As(err, &r) && r.ErrorName == "machine_exists" {
				err = fmt.Errorf("%v\n%s already exists: re-run agora install and choose \"Replace machine %s\" (confirmed in Agora), or another name", err, dc.MachineName, dc.MachineName)
			}
		default:
			tok, name, pubKey, err = EnrollShortCode(in.url, dc.MachineName, in.account(), av.Row)
		}
		if err == nil {
			err = WriteToken(in.c.Token, tok, true)
		}
		tok = ""
		if err != nil {
			av.Fail(err)
			return Refusal
		}
		in.token, in.name = ReadToken(in.c.Token), name
		if pubKey != "" {
			in.publicationKey = pubKey
		}
		av.Row(fmt.Sprintf("machine %s enrolled; token in %s (0600), never displayed", name, in.c.Token))
		av.Succeed()
	}

	av.Start("Configuration")
	if err := in.configure(dc.Exclusions(d), in.retainedBinaries(d, dc), av); err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Succeed()

	av.Start("Choices sent to Agora")
	body := ChoicesBody(d, dc)
	cl := api.New(in.url, in.token)
	if _, err := cl.Do("PUT", "/api/v3/connector/choices", choicesRequest(body), ""); err != nil {
		av.Fail(fmt.Errorf("PUT /api/v3/connector/choices: %v (choices can still be made in the Machines view)", err))
	} else {
		enabledTools, excludedTools := 0, 0
		for _, st := range body["outils"] {
			if st == "exclu" {
				excludedTools++
			} else {
				enabledTools++
			}
		}
		toolsSummary := fmt.Sprintf("%d tool(s)", enabledTools)
		if excludedTools > 0 {
			toolsSummary = fmt.Sprintf("%d tool(s) enabled (%d excluded)", enabledTools, excludedTools)
		}
		av.Row(fmt.Sprintf("%s, %d root(s), %d account(s)", toolsSummary, len(body["racines"]), len(body["comptes"])))
		av.Succeed()
	}

	av.Start("Tool hooks")
	if err := in.installHooks(dc.RetainedTools(d), av); err != nil {
		av.Fail(err)
		return Refusal
	}
	av.Succeed()

	// Shell(agora) in cli-config.json, if cursor-agent is selected.
	// Unreadable or malformed file: we warn and continue.
	av.Start("cursor-agent permission")
	line, fatal := permissionFollowUp(in.setCLIPermission(dc.RetainedTools(d)))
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

	in.verify(dc.RetainedTools(d), av)
	in.reportInstructions(dc.RetainedTools(d), func(r string) bool { return retainedRoot(d, dc, r) }, av)
	in.report(av)
	return OK
}

// retainedRoot: is the root ticked?
func retainedRoot(d *Detection, dc Decisions, root string) bool {
	for _, e := range d.Items {
		if e.Kind == KindRoot && e.Key == root {
			return dc.IsChecked(e.ID)
		}
	}
	return false
}

// retainedBinaries: the detected path of the selected tools.
func (in *installation) retainedBinaries(d *Detection, dc Decisions) map[string]string {
	out := map[string]string{}
	for name := range dc.RetainedTools(d) {
		if p := d.binaries[name]; p != "" {
			out[name] = p
		}
	}
	return out
}

// VerificationWait: the time left to the service to read Agora's choices
// before judging its capabilities.
var VerificationWait = 20 * time.Second

// choicesNotYetRead: the service has not applied yet the choices just sent
// back. "à confirmer", or still "exclu" for a selected tool (ticking
// cursor-ide again made the check fail before this application). Another
// reason (binary not found…) is already the judgement, we do not repeat it.
func choicesNotYetRead(lines []string) bool {
	s := strings.Join(lines, "\n")
	return strings.Contains(s, connector.ToConfirm) || strings.Contains(s, connector.IsExcluded)
}

// verify: can each selected tool spawn and terminate a session, seen from
// the SERVICE (its PATH, its choices)? Yes or no, with the reason and the
// action. As long as the service has not read again the choices just sent
// back, we wait (to be confirmed, or still excluded).
func (in *installation) verify(retained map[string]bool, av *Progress) {
	if len(retained) == 0 {
		return
	}
	av.Start("Verification: spawn and terminate")
	end := time.Now().Add(VerificationWait)
	var ok bool
	var lines []string
	for {
		view, err := toolSignal(in.o.Computer, in.c.Socket)
		if err != nil {
			av.Skip("service does not report its tools (" + err.Error() + "): run agora status later")
			return
		}
		ok, lines = connector.VerifyCapabilities(view, retained)
		if ok || time.Now().After(end) || !choicesNotYetRead(lines) {
			break
		}
		time.Sleep(time.Second)
	}
	for _, l := range lines {
		av.Row(l)
		av.Report("verification: " + l)
	}
	if ok {
		av.Succeed()
		return
	}
	av.Fail(errors.New("an expected capability is missing (above): the machine is installed, but not everything it needs works yet"))
}

// toolSignal: the service's view of the tools (signal `outils`).
func toolSignal(m contract.Machine, socket string) ([]any, error) {
	g, err := grammar.Embedded()
	if err != nil {
		return nil, err
	}
	rep, err := local.SendCompat(m, socket, map[string]any{"v": g.Protocol, "command": connector.ToolSignal, "signal": nil},
		local.Limits{MaxReply: g.Limits.MaxReply, Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	if _, ok := rep["tools"]; !ok {
		return nil, fmt.Errorf("connector version does not support the tools signal")
	}
	return connector.ViewFromResponse(rep["tools"]), nil
}

// setUpFolder: ~/.agora (0700) and its subfolders; the binary in place if
// it runs from elsewhere.
func (in *installation) setUpFolder() (bool, error) {
	for _, d := range []string{in.c.Folder, in.c.Bin, in.c.State, in.c.Run, filepath.Dir(in.c.Journal), in.c.Backups} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return false, err
		}
	}
	if err := os.Chmod(in.c.Folder, 0o700); err != nil {
		return false, err
	}
	if err := machine.ProtectDir(in.c.Folder); err != nil { // Windows: user-only ACL
		return false, fmt.Errorf("%s: cannot set user-only ACL (%v)", in.c.Folder, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	target, _ := filepath.EvalSymlinks(in.c.Binary)
	if target == exe {
		return false, nil
	}
	if machine.IsRegularFile(in.c.Binary) {
		if sameContents(exe, in.c.Binary) {
			return false, nil
		}
		if err := update.Release(in.c.Previous); err != nil { // Windows: an old binary still running
			return false, err
		}
		if err := os.Rename(in.c.Binary, in.c.Previous); err != nil {
			return false, err
		}
	}
	if err := machine.Copy(exe, in.c.Binary); err != nil {
		return false, err
	}
	return true, os.Chmod(in.c.Binary, 0o755)
}

func sameContents(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// configure: config.json with the address and the exclusions (created if
// missing; a backup if it changes).
func (in *installation) configure(exclusions []string, binaries map[string]string, av *Progress) error {
	conf, err := readConf(in.c.Config)
	if err != nil {
		return fmt.Errorf("%s : %v", in.c.Config, err)
	}
	before := pyjson.Dumps(conf, 1)
	if pyjson.Str(conf.Get("url")) != in.url {
		conf.Set("url", in.url)
	}
	// A type assertion, not pyjson.Str: an absent key would read "None" and the
	// publication key would never be pinned.
	pinned, _ := conf.Get("cle_publication").(string)
	if in.publicationKey != "" && strings.TrimSpace(pinned) == "" {
		if _, err := update.ParsePublicKey(in.publicationKey); err == nil {
			conf.Set("cle_publication", strings.TrimSpace(in.publicationKey))
		}
	}
	AddExclusions(conf, exclusions)
	// The path of each selected tool, which the service's reduced PATH would
	// not necessarily find (nvm…).
	connector.SetBinaries(conf, binaries)
	if pyjson.Dumps(conf, 1) == before && machine.IsRegularFile(in.c.Config) {
		av.Row("config.json: already up to date")
		return nil
	}
	if machine.IsRegularFile(in.c.Config) {
		if _, err := machine.Backup(in.c.Config, in.c.Backups); err != nil {
			return err
		}
	}
	if err := writeConf(in.c.Config, conf); err != nil {
		return err
	}
	av.Row("config.json : " + in.c.Config)
	for _, e := range exclusions {
		av.Row("excluded from discovery: " + e)
	}
	var names []string
	for o := range binaries {
		names = append(names, o)
	}
	sort.Strings(names)
	for _, o := range names {
		if b := connector.ConfiguredBinary(conf, o); b != "" {
			av.Row(fmt.Sprintf("tools.%s.binary : %s", o, b))
		}
	}
	return nil
}

// installHooks: the hooks of the selected tools (contrat.Hooks); those of the
// others removed. A tool without this capability simply has nothing to set.
func (in *installation) installHooks(retained map[string]bool, av *Progress) error {
	for _, o := range theTools(in.o.Computer) {
		h, ok := o.(contract.Hooks)
		if !ok {
			continue
		}
		var l string
		var err error
		if retained[o.Name()] {
			l, err = h.Install(in.c.Binary)
		} else {
			l, err = h.Remove()
		}
		if err != nil {
			return err
		}
		av.Row(l)
	}
	return nil
}

// setUpService: the unit (launchd, task), enabled, then the socket awaited.
func (in *installation) setUpService(av *Progress, restart bool) error {
	l, err := LocalService(in.o.Computer).Install(in.c.Binary, in.c.Backups, restart)
	if err != nil {
		return err
	}
	av.Row(l)
	if WithoutActivation() {
		if Ping(in.o.Computer, in.c.Socket, time.Second) {
			av.Row("service is responding on " + in.c.Socket)
		}
		return nil
	}
	if !Ping(in.o.Computer, in.c.Socket, ServiceWait) {
		return fmt.Errorf("service did not respond on %s after %s (%s)", in.c.Socket, ServiceWait, in.o.Computer.LogHint())
	}
	av.Row("service is responding on " + in.c.Socket)
	return nil
}

// Ping: does the service answer "ping" on its socket, within the delay?
func Ping(m contract.Machine, socket string, timeout time.Duration) bool {
	g, err := grammar.Embedded()
	if err != nil {
		return false
	}
	end := time.Now().Add(timeout)
	for {
		rep, err := local.SendCompat(m, socket, map[string]any{"v": g.Protocol, "command": "ping"},
			local.Limits{MaxReply: g.Limits.MaxReply, Timeout: 2 * time.Second})
		if err == nil && rep.Output() == "pong" {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(300 * time.Millisecond)
	}
}
