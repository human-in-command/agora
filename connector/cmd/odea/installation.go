package main

// `odea install`, `odea enroll`, `odea uninstall` and `odea update`. The
// options of these subcommands have an English name; the French one they had
// before stays accepted (formerOptionNames).

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/installation"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
	"agora/connector/internal/state"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

const installHelp = `odea install [--code C] [--account ID] [--url U] [--machine NAME] [--text] [--yes] [--review]

Installs Odea on this machine. The simplest way: in Odea, menu, Machines
view, "Connect a machine", then paste the line it gives:
curl -fsS https://odea.example.com/api/v3/installer | sh -s -- K7QM-2XPA

1. Detection: tools (Claude Code, ZCode), repository folders, and
the former Odea installation if any is left (agora-hook hooks, agora-relay relay, ~/.local/share/agora,
~/.config/agora/token* tokens, the ~/.claude/skills/agora skill that
describes the v1 API) — everything pre-ticked, except the former
installation: tick what must be removed (a token still valid is
revoked before being erased; the identity*.txt keys, removed from the
machines, are no longer kept: nothing reads them any more, the cleanup
does not offer them). The rest is not asked and is set later in the
Machines view: accounts are read, Docker environments are left out, a
project is approved only if Claude Code already trusts it.
2. Confirmation on a local page (or in text: without a display, over SSH,
--text). The machine's name is checked before the validation; if it
already exists: "Reconnect" on that machine's card, Machines view, or
another name.
3. Enrollment, choices sent up to Odea, hooks, link, service; no skill is
set (the welcome sheet of each session refers to odea help), and the
minimal agora skill of a previous installation is removed if it was not
modified; the path of each tool is written in ~/.agora/config.json
(tools.<tool>.binary: the service does not have the terminal's PATH —
nvm…).
4. Check: can each tool spawn and terminate a session? Yes or no, with
the reason and what to do (see also odea state).
Run again on an already installed machine: checks and repairs, without a page.

--code C     installation code (8 characters, e.g. K7QM-2XPA; a leftover of
a paste such as "~" is removed)
--account ID without a code: your Odea identifier; the machine will belong
to this account, the only one to approve the short code
(default: the account of the token present). Only the admin of
the platform approves a short code: any other account takes
--code ("Connect a machine", Machines view)
--url U      address of Odea (default: config.json, otherwise ODEA_URL, e.g. https://odea.example.com)
--machine N  name to enroll (default: hostname -s; lowercase letters, digits,
hyphens, 63 characters at most)
--text       the numbered list in the terminal, without a page; outside a
terminal (pipe, file): the list, then a refusal (code 1) — the
cleanup is ticked by the human, in a terminal or on the page
--yes        everything as detected, without a question (cleans nothing)
--review     reopen the page on an already installed machine

Setting of a tool the service cannot find: in ~/.agora/config.json,
"tools": {"claude-code": {"binary": "/absolute/path/to/claude"}}
(the service detects it again on its own at startup if this path disappears).
`

const uninstallHelp = `odea uninstall [--all]

Detaches the served sessions, stops and removes the service, removes the
hooks and the link, deletes ~/.odea except its backups (--all: them too).
`

const enrollHelp = `odea enroll [--code C] [--account ID] [--url U] [--machine NAME] [--replace]

Enrolls the machine, without installing anything else (odea install does
it, and more): by the installation code, otherwise by a short code to
approve in Odea (Enrollments view). The token goes to ~/.odea/token
(0600), never displayed.

The short code is approved only by the admin of the platform: any other
account takes an installation code, "Connect a machine" button of its
Machines view, and passes it to --code.

--code C     installation code (e.g. K7QM-2XPA), created in YOUR interface:
the machine will belong to your account
--account ID without a code: your Odea identifier; only this account
approves the short code (default: the account of the token
present), and only if it is the admin of the platform
--url U      address of Odea (default: config.json, otherwise ODEA_URL, e.g. https://odea.example.com)
--machine N  name to enroll (default: hostname -s)
--replace    replace the token already present in ~/.odea/token

A machine of this name already exists in Odea: without a code, its owner
approves with "Replace machine X" (its former token is revoked).
`

// systemHelps: `odea help <command>` of the system subcommands (outside
// the served grammar, they would answer "unknown command").
var systemHelps = map[string]string{
	"install":   installHelp,
	"enroll":    enrollHelp,
	"uninstall": uninstallHelp,
	"update":    updateHelp,
	"off":       offHelp,
	"on":        offHelp,
	"version":   "odea version [--number]\n\n  The version of the binary (--number: the number alone).\n",
	"state": `odea state [--detect]

Read only: the version, ~/.odea and its pointers (service, hooks, link),
the connector, and the tools as the SERVICE sees them — path, spawn and
terminate (yes, or no with the reason and what to do), and the gap with
this terminal (a tool the terminal finds and not the service); then the
files of the former Odea the connector found (skills, guides of the
repositories), one per line with its lines and its patterns.
--detect: what the connector would declare, without writing anything.
`,
	"connector": "odea connector [--once]\n\n  The service of the machine (started by its unit: systemd, launchd, task).\n",
	"shim":      "odea shim <tool> <event>\n\n  Called by the hooks of the tools (start, before a tool); not by hand.\n",
	"wait":      "odea wait\n\n  The watch of a session: it waits for its messages (started by the shim).\n",
}

const updateHelp = `odea update [--check] [--force] [--url U]

Updates the binary from Odea: manifest, ed25519 signature, trial, atomic
replacement (the former one kept as odea.precedent). The service does it
on its own every hour. --check: only says whether there is a better one.
Before restarting the service, suspends its delivery (no new turn starts;
the suspension lifts on its own after 90 s if the command disappears) and
waits for the end of its turns in flight (60 s at most; beyond, restarts
anyway and says so — a cut turn is taken over: the conversation resumes on
its own, its message handed back to the mailbox) — except that of the
command itself when it is run from a session (the service removes it from
the wait). --force: restarts without waiting and says which turns in
flight are cut — the command's turn included when its engine lives in the
service. Says "service restarted" only when the new version answers on the
socket (45 s at most).
`

// formerOptionNames: the French names of the options of the system
// subcommands, still accepted — a hand that types them, a script written
// before. They resolve to the English name when this one belongs to the call
// (the same French name can be the former name of two English ones:
// `--verifier` is `--check` of `update` and `--number` of `version`).
var formerOptionNames = map[string][]string{
	"compte":        {"account"},
	"texte":         {"text"},
	"oui":           {"yes"},
	"revoir":        {"review"},
	"remplacer":     {"replace"},
	"tout":          {"all"},
	"verifier":      {"check", "number"},
	"forcer":        {"force"},
	"apres-arret":   {"after-shutdown"},
	"detecter":      {"detect"},
	"mesurer-local": {"measure-local"},
	"une-fois":      {"once"},
	"avec-agora":    {"with-agora"},
}

// englishOption: the English name of an option of the system subcommands
// (without its dashes), `name` as is when it has no former French one among
// `known`.
func englishOption(name string, known ...string) string {
	for _, english := range formerOptionNames[name] {
		for _, k := range known {
			if k == english {
				return english
			}
		}
	}
	return name
}

// lineOptions: --name value, --name=value and flags; error otherwise. The
// French names of `values` and `flags` are accepted like the English ones.
func lineOptions(argv []string, values, flags []string) (map[string]string, map[string]bool, error) {
	v, d := map[string]string{}, map[string]bool{}
	contains := func(l []string, s string) bool {
		for _, x := range l {
			if x == s {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		name, val, equal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		name = englishOption(name, append(append([]string(nil), values...), flags...)...)
		switch {
		case !strings.HasPrefix(a, "--"):
			return nil, nil, fmt.Errorf("unexpected argument: %s", a)
		case contains(values, name) && equal:
			v[name] = val
		case contains(values, name) && i+1 < len(argv):
			v[name] = argv[i+1]
			i++
		case contains(flags, name) && !equal:
			d[name] = true
		default:
			return nil, nil, fmt.Errorf("unknown or incomplete option: %s", a)
		}
	}
	return v, d, nil
}

func helpRequested(argv []string) bool {
	for _, a := range argv {
		if a == "-h" || a == "--help" || a == "--aide" {
			return true
		}
	}
	return false
}

func runInstall(m contract.Machine, argv []string, entry io.Reader, output io.Writer) int {
	if helpRequested(argv) {
		io.WriteString(output, installHelp)
		return grammar.OK
	}
	v, d, err := lineOptions(argv, []string{"code", "account", "url", "machine"}, []string{"text", "yes", "review"})
	if err != nil {
		_, _ = fmt.Fprintf(output, "usage: %v → odea install --help\n", err)
		return grammar.USAGE
	}
	return installation.Install(installation.Options{URL: v["url"], Code: v["code"], Machine: v["machine"],
		Account: v["account"],
		Text:    d["text"], Yes: d["yes"], Review: d["review"], Input: entry, Output: output, Computer: m})
}

func runUninstall(m contract.Machine, argv []string, output io.Writer) int {
	if helpRequested(argv) {
		io.WriteString(output, uninstallHelp)
		return grammar.OK
	}
	_, d, err := lineOptions(argv, nil, []string{"all"})
	if err != nil {
		_, _ = fmt.Fprintf(output, "usage: %v → odea uninstall --help\n", err)
		return grammar.USAGE
	}
	return installation.Uninstall(installation.UninstallOptions{All: d["all"], Output: output, Machine: m})
}

// localURL: --url, otherwise config.json, otherwise ODEA_URL.
func localURL(explicit string, c state.Paths) string {
	if explicit != "" {
		return strings.TrimRight(explicit, "/")
	}
	if b, err := os.ReadFile(c.Config); err == nil {
		if v, err := pyjson.Load(b); err == nil {
			if u, ok := pyjson.Obj(v).Get("url").(string); ok && u != "" {
				return strings.TrimRight(u, "/")
			}
		}
	}
	if u := config.Read().URL; u != "" {
		return strings.TrimRight(u, "/")
	}
	return installation.DefaultURL
}

func runEnroll(argv []string, output io.Writer) int {
	if helpRequested(argv) {
		io.WriteString(output, enrollHelp)
		return grammar.OK
	}
	v, d, err := lineOptions(argv, []string{"code", "account", "url", "machine"}, []string{"replace"})
	if err != nil {
		_, _ = fmt.Fprintf(output, "usage: %v → odea enroll --help\n", err)
		return grammar.USAGE
	}
	c, err := state.Here()
	if err != nil {
		_, _ = fmt.Fprintf(output, "odea enroll: %v\n", err)
		return grammar.REFUSAL
	}
	if v["code"] != "" {
		code, err := installation.CleanCode(v["code"])
		if err != nil {
			_, _ = fmt.Fprintf(output, "odea enroll: %v\n", err)
			return grammar.USAGE
		}
		v["code"] = code
	}
	name := v["machine"]
	if name == "" && v["code"] == "" {
		name = installation.DefaultName()
	}
	if name != "" && !installation.ValidMachineName(name) {
		_, _ = fmt.Fprintf(output, "odea enroll: invalid machine name %q (--machine to give it)\n", name)
		return grammar.USAGE
	}
	existingToken := c.ExistingToken()
	if installation.ReadToken(existingToken) != "" && !d["replace"] {
		_, _ = fmt.Fprintf(output, "odea enroll: %s already exists; it is not overwritten (--replace to replace it)\n", existingToken)
		return grammar.USAGE
	}
	url := localURL(v["url"], c)
	if url == "" {
		_, _ = fmt.Fprintln(output, "odea enroll: address of Odea missing (--url https://odea.example.com, ODEA_URL or ~/.agora/config.json)")
		return grammar.USAGE
	}
	var tok, machineName, pubKey string
	if v["code"] != "" {
		tok, machineName, pubKey, err = installation.ExchangeCode(url, v["code"], name)
	} else {
		// the account the machine will belong to; otherwise that of the
		// token present.
		account := v["account"]
		if account == "" {
			account = installation.TokenAccount(url, installation.ReadToken(existingToken))
		}
		tok, machineName, pubKey, err = installation.EnrollShortCode(url, name, account, func(l string) { fmt.Fprintln(output, l) })
	}
	if err == nil {
		err = installation.WriteToken(c.Token, tok, true)
	}
	tok = ""
	if err != nil {
		_, _ = fmt.Fprintf(output, "odea enroll: %v\n", err)
		return grammar.REFUSAL
	}
	enrolledMachine := machineName
	if enrolledMachine == "" {
		enrolledMachine = name
	}
	if cerr := installation.SaveEnrollConfig(c.Config, url, enrolledMachine); cerr != nil {
		fmt.Fprintf(output, "config warning: %v\n", cerr)
	}
	if pubKey != "" {
		if _, perr := update.PinPublicationKey(c.Config, pubKey); perr != nil {
			fmt.Fprintf(output, "publication key warning: %v\n", perr)
		}
	}
	fmt.Fprintf(output, "Token of %s written to %s (0600). It is never displayed.\n", machineName, c.Token)
	return grammar.OK
}

// tryBinary: `<binary> version --verifier`, 10 s at most. The former name
// on purpose: the candidate may be older than this binary (a manifest served
// again), it must understand the call.
func tryBinary(binary string) (string, error) {
	cmd, end := machine.CommandWithTimeout(10*time.Second, binary, "version", "--verifier")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		// The failure is said — exit code and stderr returned with the error
		// (a detached daemon died with 0xc0000142 without the log saying
		// more).
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return string(out), fmt.Errorf("exit %d, stderr %q : %w",
				ee.ExitCode(), strings.TrimSpace(string(ee.Stderr)), err)
		}
	}
	return string(out), err
}

func runUpdate(hostMachine contract.Machine, argv []string, output io.Writer) int {
	if helpRequested(argv) {
		io.WriteString(output, updateHelp)
		return grammar.OK
	}
	v, d, err := lineOptions(argv, []string{"url"}, []string{"check", "force", "after-shutdown"})
	if err != nil {
		_, _ = fmt.Fprintf(output, "usage: %v → odea update --help\n", err)
		return grammar.USAGE
	}
	c, err := state.Here()
	if err != nil {
		_, _ = fmt.Fprintf(output, "odea update: %v\n", err)
		return grammar.REFUSAL
	}
	if d["after-shutdown"] {
		return afterShutdown(c, output)
	}
	url := localURL(v["url"], c)
	if url == "" {
		_, _ = fmt.Fprintln(output, "update: address of Odea missing (--url https://odea.example.com, ODEA_URL or ~/.agora/config.json)")
		return grammar.USAGE
	}
	token := installation.ReadToken(c.ExistingToken())
	m, err := update.ReadManifest(url, token)
	if err != nil {
		fmt.Fprintf(output, "update: %v\n", err)
		if err == update.ErrNoVersion {
			return grammar.OK
		}
		return grammar.UNREACHABLE
	}
	name := ""
	if token != "" {
		if cfg, err := installation.Configuration(url, token); err == nil {
			name = pyjson.Str(cfg.Get("machine"))
		}
	}
	target, reason := update.Pick(m, name, update.Read(c.Update))
	if target == nil {
		fmt.Fprintf(output, "update: %s\n", reason)
		return grammar.OK
	}
	if d["check"] {
		fmt.Fprintf(output, "update: %s available (this version: %s)\n", m.Version, version.Version)
		return grammar.OK
	}
	// If the service is going to be restarted, first wait for the end of the
	// turns it has in flight (at most update.MaxTurnsWait), asked through
	// its socket — between the trial of the binary and its replacement. The
	// drain — the service's delivery is suspended during this wait (no new
	// turn starts); `suspendue` stays noted, to lift it if the installation
	// fails (the service would still live, mute — the suspension now carries
	// a deadline, the service never stays mute by accident). The drain does
	// not wait for itself — the signal carries the version and the command's
	// identification variables; the service removes the calling session's
	// turn (designated as in the rest of the CLI). From a terminal without a
	// session: everyone is waited for, as before. Each step is said, with
	// the time: the next incident reads at a glance.
	updateJournal := func(l string) { fmt.Fprintln(output, time.Now().Format("15:04:05")+" · "+l) }
	var wait func()
	suspendedOne := false
	if s := hostMachine.Service(); s != nil && !installation.WithoutActivation() {
		wait = func() {
			// called between the successful trial and the replacement: the
			// trial has just passed.
			updateJournal("update: binary " + m.Version + " tried; replacement after the drain of the turns in flight")
			suspendServiceDelivery(hostMachine, "update "+m.Version+" asked at the socket", updateJournal)
			suspendedOne = true
			inFlight := func() []string { return serviceTurnsInFlight(hostMachine, m.Version, drainHints()) }
			if d["force"] {
				update.ForceTurns(func() []string { return serviceTurnsInFlight(hostMachine, "", nil) }, updateJournal)
				return
			}
			update.AwaitTurns(inFlight, update.MaxTurnsWait, update.TurnsWaitStep, nil, updateJournal)
		}
	}
	if err := update.Install(m, target, c, tryBinary, wait); err != nil {
		fmt.Fprintf(output, "update refused: %v (nothing is replaced)\n", err)
		if suspendedOne {
			liftServiceDelivery(hostMachine, updateJournal)
		}
		return grammar.REFUSAL
	}
	updateJournal(fmt.Sprintf("update: %s installed (%s; the former one kept as %s)", m.Version, c.Binary, c.Previous))
	if s := hostMachine.Service(); s != nil && !installation.WithoutActivation() {
		// On Windows, the connector in place can live outside the task
		// (schtasks /End does not reach it): stopped through its socket if
		// it knows how, otherwise the new version takes over.
		stopBeforeRestart(hostMachine, m.Version, func(l string) { fmt.Fprintln(output, l) })
		if err := s.Restart(); err != nil {
			fmt.Fprintf(output, "service not restarted (%v): it will do it on its own when it sees the binary change\n", err)
			if suspendedOne {
				liftServiceDelivery(hostMachine, updateJournal)
			}
			return grammar.OK
		}
		// "restarted" only if the new version answers.
		view, answers := awaitVersion(hostMachine, m.Version, restartVersionWait)
		l, ok := restartLine(m.Version, view, answers, runtime.GOOS)
		fmt.Fprintln(output, l)
		if !ok {
			return grammar.UNREACHABLE
		}
	}
	return grammar.OK
}

// restartVersionWait: the time left to the new version to answer on the
// socket after the restart of the service.
const restartVersionWait = 45 * time.Second

// serviceTurnsInFlight: the turns in flight of the machine's service, through
// its socket (turns_in_flight signal). No-empty `version` marks the drain of
// an update — the signal carries the version and the command's `indices`,
// the service designates its calling session there (as the rest of the CLI
// does) and removes its turn from the returned list. Empty: the whole list
// (an older version, or --force which cuts everything, calling turn
// included). Service unreachable: none (nothing is in flight in a stopped
// service); service of a version without this signal: none known, the
// restart happens without waiting (as before the wait existed).
func serviceTurnsInFlight(m contract.Machine, version string, hints map[string]string) []string {
	signal := map[string]any{}
	if version != "" {
		signal["update"] = version
		if len(hints) > 0 {
			signal["hints"] = hints
		}
	}
	rep := shim.SendSignal(m, turnsInFlightSignal, signal, 5*time.Second, false)
	l, _ := rep["turns"].([]any)
	var out []string
	for _, t := range l {
		if s, ok := t.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// drainHints: the identification variables set in the command's
// environment (those of the grammar: ODEA_SESSION_ID/CODE, then the tools'
// variables), so that the service designates its calling session as the rest
// of the CLI does.
func drainHints() map[string]string {
	hints := map[string]string{}
	if g, err := grammar.Embedded(); err == nil {
		for _, k := range g.Hints {
			if v := os.Getenv(k); v != "" {
				hints[k] = v
			}
		}
	}
	return hints
}

// suspendServiceDelivery / liftServiceDelivery: the drain of a
// redeployment, asked from the service through its socket. The command
// passes its `reason` (version, by whom), said in the service log — an older
// version does not send one, the previous text holds. Service of a version
// without these signals, or unreachable: nothing — the restart will also
// wait for the turns started in the meantime, nothing else changes.
func suspendServiceDelivery(m contract.Machine, reason string, journal func(string)) {
	signal := map[string]any{}
	if reason != "" {
		signal["reason"] = reason
	}
	if shim.SendSignal(m, suspendDeliverySignal, signal, 5*time.Second, false) == nil {
		journal("update: the delivery of the service is not suspended (unknown signal or unreachable service)")
	}
}

func liftServiceDelivery(m contract.Machine, journal func(string)) {
	if shim.SendSignal(m, liftDeliverySignal, nil, 5*time.Second, false) != nil {
		journal("update: delivery of the service resumed")
	}
}

// afterShutdown: run by ExecStopPost with the PREVIOUS version: counts the
// crash of the version on trial, and restores it if the new one does not
// start.
func afterShutdown(c state.Paths, output io.Writer) int {
	e := update.Read(c.Update)
	clean := os.Getenv("SERVICE_RESULT") == "success"
	e2, rollBack := update.AfterShutdown(e, time.Now().UTC(), clean)
	if e2.Trial == "" {
		return grammar.OK
	}
	if !rollBack {
		_ = update.Write(c.Update, e2)
		if !clean && !e2.Ready {
			fmt.Fprintf(output, "update: version %s crashed (%d crash(es)); back to %d\n", e2.Trial, len(e2.Crashes), update.MaxCrashes)
		}
		return grammar.OK
	}
	_ = update.Write(c.Update, e2)
	v, err := update.RollBack(c)
	if err != nil {
		fmt.Fprintf(output, "update: rollback failed (%v)\n", err)
		return grammar.REFUSAL
	}
	fmt.Fprintf(output, "update: version %s does not start: back to the previous one (%s), %s refused until the next one\n", v, e.Previous, v)
	return grammar.OK
}
