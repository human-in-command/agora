// Command agora: the single binary of Odea's machine client.
//
// Dispatch only: the system subcommands (`version`, `state`, `connector`,
// `shim`, `wait`, `off`, `on`, `install`, `enroll`, `uninstall`, `update`,
// and their former French names), otherwise one of the agent's commands
// (`odea read 35`…), parsed by the grammar and sent to the machine's
// service through its local socket. Everything it prints is in English; the
// French names stay accepted.
//
// The targeted socket: that of the service (`~/.odea/run/odea.sock`), or
// `ODEA_SOCKET`.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/installation"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/operations"
	"agora/connector/internal/shim"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/zcode"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

func main() {
	if len(os.Args) < 2 || systemName(os.Args[1]) != "wait" { // the watch says its own stop
		interruption := make(chan os.Signal, 1)
		signal.Notify(interruption, os.Interrupt)
		go func() { <-interruption; os.Exit(130) }()
	}
	// m: the machine, created only once here (assembly point), then injected
	// everywhere it is needed.
	m := machine.LocalePath()
	os.Exit(launch(m, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// formerSystemNames: the French names of the system subcommands, still
// accepted. Units, hooks and watch commands already written on machines use
// them, and so does a previous binary after a rollback.
var formerSystemNames = map[string]string{
	"aide":          "help",
	"etat":          "state",
	"connecteur":    "connector",
	"cale":          "shim",
	"attendre":      "wait",
	"installer":     "install",
	"enroler":       "enroll",
	"desinstaller":  "uninstall",
	"mettre-a-jour": "update",
}

// typedByHand: the French names counted when used. The others are written by
// the connector itself (service unit, hooks, watch command): their count would
// never stop moving.
var typedByHand = map[string]bool{"etat": true, "installer": true, "enroler": true, "desinstaller": true,
	"mettre-a-jour": true}

// systemName: the name of a system subcommand, whichever way it is typed.
func systemName(word string) string {
	if name, ok := formerSystemNames[word]; ok {
		return name
	}
	return word
}

// frenchSystemWords: the French words of a system call to count.
func frenchSystemWords(argv []string) []string {
	if len(argv) == 0 || !typedByHand[argv[0]] {
		return nil
	}
	for _, a := range argv[1:] {
		if a == "--apres-arret" { // the service unit, not a person
			return nil
		}
	}
	return argv[:1]
}

func launch(m contract.Machine, argv []string, entry *os.File, output, errs io.Writer) int {
	if len(argv) == 2 && systemName(argv[0]) == "help" {
		if t, ok := systemHelps[systemName(argv[1])]; ok {
			io.WriteString(output, t)
			return grammar.OK
		}
	}
	if words := frenchSystemWords(argv); words != nil {
		if paths, err := state.Here(); err == nil {
			state.CountFrench(paths.French, words)
		}
	}
	if len(argv) > 0 {
		switch systemName(argv[0]) {
		case "__relais-zcode", "__relais-gemini", "__relais-pi":
			// the detached relay of a stdio engine (zcode app-server or agy
			// acp) — all the generic logic lives in tools/zcode/relay.go,
			// limited to this dispatch.
			return zcode.RelayMain(m, argv[1:])
		case "version", "--version", "-v":
			return runVersion(argv[1:], output)
		case "state":
			if o := readOptions(argv[1:]); o.detect || o.measureLocal {
				return runStateDetect(m, o, output)
			}
			return runState(m, output)
		case "connector":
			return runConnector(m, beforeService(argv[1:]), output)
		case "shim":
			var e io.Reader = strings.NewReader("")
			if entry != nil {
				e = entry
			}
			return runShim(m, argv[1:], e, output, errs)
		case "wait":
			return runWait(m, argv[1:], output)
		case "off":
			return runOff(m, argv[1:], output)
		case "on":
			return runOn(m, argv[1:], output)
		case "install":
			var e io.Reader = os.Stdin
			if entry != nil {
				e = entry
			}
			return runInstall(m, argv[1:], e, output)
		case "enroll":
			return runEnroll(argv[1:], output)
		case "uninstall":
			return runUninstall(m, argv[1:], output)
		case "update":
			return runUpdate(m, argv[1:], output)
		}
	}
	return command(m, argv, entry, output, errs)
}

func runVersion(argv []string, output io.Writer) int {
	if len(argv) == 1 && (argv[0] == "--number" || argv[0] == "--verifier") { // the former name stays
		fmt.Fprintln(output, version.Version)
		return grammar.OK
	}
	fmt.Fprintln(output, version.Text())
	return grammar.OK
}

// runState: read only. The version, the single folder, its checked pointers,
// whether the connector answers ("ping", without session or write), its
// tools and the files of the old Odea it found.
func runState(m contract.Machine, output io.Writer) int {
	fmt.Fprintln(output, version.Text())
	if c, err := state.Here(); err == nil {
		what := "absent (set by odea install)"
		if c.Present() {
			what = "present"
		}
		fmt.Fprintf(output, "folder %s: %s\n", c.Folder, what)
		if c.Present() {
			for _, l := range installation.PointersState(c, m) {
				fmt.Fprintln(output, l)
			}
			if e := update.Read(c.Update); e.Trial != "" {
				fmt.Fprintf(output, "update: version %s on trial (ready: %v)\n", e.Trial, e.Ready)
			}
		}
	}
	g, err := grammar.Embedded()
	if err != nil {
		fmt.Fprintf(output, "grammar: %v\n", err)
		return grammar.REFUSAL
	}
	address := localAddress(m)
	rep, err := local.SendCompat(m, address, map[string]any{"v": g.Protocol, "command": "ping"},
		local.Limits{MaxReply: g.Limits.MaxReply, Timeout: 10 * time.Second})
	if err != nil {
		// "absent", and whether a process still holds the lock.
		held, pid := false, 0
		if c, e := state.Here(); e == nil && machine.LockHeld(c.Lock) {
			raw, _ := os.ReadFile(c.Lock)
			held, pid = true, update.ReadLockPID(raw)
		}
		fmt.Fprintln(output, connectorMissingLine(address, err, held, pid, runtime.GOOS))
		return grammar.UNREACHABLE
	}
	quel, _ := rep["connector"].(string)
	// "connector" is the version of the local socket; the version of the
	// binary, from 0.1.40.
	vb := update.PingVersion(rep)
	if vb == "" {
		vb = "unknown (before 0.1.40)"
	}
	fmt.Fprintf(output, "connector: %s, answers %q (version %s, connector %s, protocol %d)\n", address, rep.Output(), vb, quel, g.Protocol)
	// the tools as the service sees them, and the gap with this terminal
	// (its PATH is not the service's).
	if r := shim.SendSignal(m, connector.ToolSignal, nil, 10*time.Second, false); r != nil {
		for _, l := range connector.ToolLines(connector.ViewFromResponse(r["tools"]), terminalPath) {
			fmt.Fprintln(output, l)
		}
		// the files of the old Odea, as the connector found them (an older
		// connector does not say them: nothing).
		if v, ok := r["stale"]; ok {
			for _, l := range connector.StaleLines(connector.ViewFromResponse(v)) {
				fmt.Fprintln(output, l)
			}
		}
	} else {
		_, _ = fmt.Fprintln(output, "tools: the connector does not say them (old version: odea update)")
	}
	return grammar.OK
}

// terminalPath: what the PATH of this terminal finds ("": nothing).
func terminalPath(exe string) string {
	p, err := exec.LookPath(exe)
	if err != nil {
		return ""
	}
	return p
}

// command: the `main()` of `clients/agora`, ported as is.
func command(m contract.Machine, argv []string, entry *os.File, output, errs io.Writer) int {
	g, err := grammar.Embedded()
	if err != nil {
		fmt.Fprintf(output, "refusal grammar: %v → tell the machine's owner\n", err)
		return grammar.REFUSAL
	}
	r, err := g.Parse(argv)
	if err != nil {
		code := usage(err, output)
		reportUnreadable(m, g, argv)
		return code
	}
	if r.Command == "help" {
		name, _ := r.Args["command"].(string)
		text, err := g.Help(name)
		if err != nil {
			return usage(err, output)
		}
		text += helpAddendum(runtime.GOOS, g.Command(name))
		if name == "" {
			text += "\n" + systemHelpText
		}
		io.WriteString(output, text)
		countFrench(r.French)
		return grammar.OK
	}
	// a summary cut before sending is said, like the notes.
	for _, a := range r.Warnings {
		fmt.Fprintf(errs, "(%s)\n", a)
	}
	cmd := g.Command(r.Command)
	var text *string
	// the --fichier read as text (readText removes it from the arguments),
	// to be deleted after a successful send if it is throwaway.
	throwaway := ""
	skipDeliverStdin := r.Command == "deliver" && r.Args["file"] == nil && (r.Args["payload"] != nil || r.Args["blocked"] != nil)
	if cmd.Text != "" && !skipDeliverStdin {
		if ch, ok := r.Args[textFileOption(cmd)].(string); ok {
			throwaway = ch
		}
		text, err = readText(g, cmd, entry, r.Args)
		if err != nil {
			dest := output
			if r.Command == "deliver" {
				dest = errs
			}
			code := usage(err, dest)
			reportUnreadable(m, g, argv)
			return code
		}
	}
	current, cwdErr := os.Getwd()
	if r.Command == "spawn" {
		if rawSchema, ok := r.Args["output_schema"].(string); ok && rawSchema != "" {
			cwd := ""
			if cwdErr == nil {
				cwd = current
			}
			_, normalized, err := operations.ResolveOutputSchema(rawSchema, cwd)
			if err != nil {
				code := localUsage(err, "spawn", output)
				reportUnreadable(m, g, argv)
				return code
			}
			r.Args["output_schema"] = normalized
		}
	}
	hints := sessionHints(g)
	query := map[string]any{"v": g.Protocol, "command": r.Command, "args": r.Args,
		"body": text, "json": r.JSON, "session": r.Session, "hints": hints, "french": r.French}
	if cwdErr == nil {
		commandPaths(r.Command, r.Args, current)
	}
	if r.Command == "attachment" || r.Command == "file" {
		query["tmp"] = os.TempDir()
	}
	address := localAddress(m)
	rep, err := local.Send(m, address, query, local.Limits{
		MaxReply: g.Limits.MaxReply,
		Timeout:  time.Duration(g.Limits.DelayS * float64(time.Second)),
	})
	if err != nil {
		dest := output
		if r.Command == "deliver" {
			dest = errs
		}
		fmt.Fprintf(dest, "refusal connector_unreachable: the local connector does not answer (%v) → "+
			"retry in a minute; if it does not come back, tell the machine's owner outside "+
			"Odea (%s)\n", err, m.LogHint())
		return grammar.UNREACHABLE
	}
	for _, n := range rep.Notes() {
		s, ok := n.(string)
		if !ok {
			s = fmt.Sprint(n)
		}
		if strings.HasPrefix(s, "→ ") {
			fmt.Fprintln(errs, s)
		} else {
			fmt.Fprintf(errs, "(%s)\n", s)
		}
	}
	code := rep.Code(grammar.REFUSAL)
	writeCommandOutput(r.Command, code, rep.Output(), output, errs)
	if code == grammar.OK {
		deleteThrowaway(throwaway)
	}
	return code
}

// sessionHints: the variables by which the service recognizes the session.
func sessionHints(g *grammar.Grammar) map[string]string {
	hints := map[string]string{}
	for _, k := range g.Hints {
		if v := os.Getenv(k); v != "" {
			hints[k] = v
		}
	}
	return hints
}

// reportUnreadable tells the service, for its usage totals, that a command was
// refused before reaching it: its canonical name alone, never a typed word.
// Best effort: the answer is already printed, and a silent service costs at
// most the timeout.
func reportUnreadable(m contract.Machine, g *grammar.Grammar, argv []string) {
	defer func() { _ = recover() }()
	name := ""
	for _, a := range argv {
		if c := g.Command(a); c != nil {
			name = c.Name
			break
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
	}
	hints := map[string]any{}
	for k, v := range sessionHints(g) {
		hints[k] = v
	}
	shim.SendSignal(m, operations.UsageSignal, map[string]any{"command": name, "hints": hints}, 300*time.Millisecond, false)
}

// countFrench records the French words of a call answered without the service.
func countFrench(words []string) {
	if paths, err := state.Here(); err == nil {
		state.CountFrench(paths.French, words)
	}
}

// On Windows, the PowerShell form of a text — PowerShell 5.1 turns accents
// into "?" in a pipe to odea. `cmd` nil: the list of commands. `block` has
// none: its --file is the deposited attachment.
const powerShellPipe = "Windows, PowerShell: never a text through a pipe to odea (PowerShell 5.1 turns accents into \"?\"); " +
	"the text in a UTF-8 file, then "

func helpAddendum(goos string, cmd *grammar.Command) string {
	if goos != "windows" {
		return ""
	}
	if cmd == nil {
		return powerShellPipe + "--file <path>, or --text-file <path> for odea write (odea help write).\n"
	}
	flag := textFileFlag(cmd)
	if cmd.Text == "" || flag == "" {
		return ""
	}
	// Without indentation: the closing '@ of a PowerShell here-string must open
	// its line.
	return "  " + powerShellPipe + flag + " <path> (<code>: your session's):\n" +
		"Set-Content -Encoding UTF8 -Path $env:TEMP\\odea-<code>.txt -Value @'\n" +
		"your text, accents and line breaks included\n" +
		"'@\n" +
		"odea " + cmd.Name + " … " + flag + " $env:TEMP\\odea-<code>.txt\n"
}

// textFileOption: the option that reads the text from a file, "" without one.
// The --file of `block`, `doc` and `write` is an attachment, never the text.
func textFileOption(cmd *grammar.Command) string {
	switch cmd.Name {
	case "block", "doc":
		return ""
	case "write":
		return "text_file"
	}
	return "file"
}

// textFileFlag: that option's flag, as the grammar names it; "" if the command
// has none.
func textFileFlag(cmd *grammar.Command) string {
	name := textFileOption(cmd)
	for i := range cmd.Opts {
		if name != "" && cmd.Opts[i].Name == name {
			return cmd.Opts[i].Flags[len(cmd.Opts[i].Flags)-1]
		}
	}
	return ""
}

// commandPaths: the connector runs elsewhere (its current folder, its
// TMPDIR); a command's paths are those of its current folder, made absolute
// before sending.
func commandPaths(command string, args map[string]any, current string) {
	key := map[string]string{
		"attachment": "to",
		"file":       "to",
		"attach":     "path",
		"block":      "file",
		"write":      "file",
		"doc":        "file",
		"deck":       "file",
		"travail":    "file",
	}[command]
	if key == "" {
		return
	}
	switch v := args[key].(type) {
	case string:
		if v != "" {
			args[key] = operations.AbsolutePath(v, current)
		}
	case []any:
		for i, item := range v {
			if s, ok := item.(string); ok && s != "" {
				v[i] = operations.AbsolutePath(s, current)
			}
		}
	case []string:
		for i, s := range v {
			if s != "" {
				v[i] = operations.AbsolutePath(s, current)
			}
		}
	}
}

func usage(err error, output io.Writer) int {
	if had, ok := err.(*grammar.UsageError); ok {
		fmt.Fprintln(output, had.Line())
	} else {
		_, _ = fmt.Fprintf(output, "usage: %v → odea help\n", err)
	}
	return grammar.USAGE
}

// localUsage formats a client-side *local.LocalRefusal (from pre-flight CLI
// validation such as --output-schema) as a usage error line.
func localUsage(err error, cmd string, output io.Writer) int {
	var rl *local.LocalRefusal
	if errors.As(err, &rl) {
		fmt.Fprintf(output, "usage: %s → %s\n", rl.Why, rl.WhatToDo)
		return grammar.USAGE
	}
	return usage(&grammar.UsageError{Reason: err.Error(), Command: cmd}, output)
}

// writeCommandOutput writes a command's reply text to stdout, except for
// non-zero `odea deliver` replies (including 409 Conflict), which go to
// stderr so ephemeral task workers can read contract feedback cleanly.
func writeCommandOutput(cmd string, code int, text string, output, errs io.Writer) {
	if text == "" {
		return
	}
	if cmd == "deliver" && code != grammar.OK {
		io.WriteString(errs, text+"\n")
		return
	}
	io.WriteString(output, text+"\n")
}

// Wait for the text: 10 s if it is mandatory, 0.5 s if it is optional (a
// pipe left open by the tool, with nothing in it, does not block).
func textWait(required bool) time.Duration {
	if required {
		return 10 * time.Second
	}
	return 500 * time.Millisecond
}

// readText: the text of standard input, never read from a terminal, nothing
// if the input is empty (`lire_texte` in Python).
//
// textFileOption reads the text from a file instead, the safe way with
// PowerShell 5.1; the option is not sent to the connector.
func readText(g *grammar.Grammar, cmd *grammar.Command, entry *os.File, args map[string]any) (*string, error) {
	required := cmd.Text == "requis"
	reason := fmt.Sprintf("%s expected on standard input (odea %s … <<'EOF' … EOF)", cmd.NameText, cmd.Name)
	if flag := textFileFlag(cmd); flag != "" {
		reason += " or in " + flag + " <path>"
	}
	if files, _ := args["file"].([]any); cmd.Name == "write" && len(files) > 0 {
		reason = "nothing was sent: --file only attaches. To send the file's text: " + writeFromFile(args, files[0])
	}
	missingOne := &grammar.UsageError{Reason: reason, Command: cmd.Name}
	nothing := func() (*string, error) {
		if required {
			return nil, missingOne
		}
		return nil, nil
	}
	option := textFileOption(cmd)
	path, _ := args[option].(string)
	if cmd.Name == "write" {
		delete(args, option) // an option of this program only, even unset
	}
	if path != "" {
		delete(args, option)
		text, err := readTextFile(path, g.Limits.MaxText, entryPages())
		if err != nil {
			return nil, &grammar.UsageError{Reason: err.Error(), Command: cmd.Name}
		}
		if strings.TrimSpace(text) == "" {
			return nothing()
		}
		return &text, nil
	}
	if entry == nil {
		return nothing()
	}
	if st, err := entry.Stat(); err != nil || st.Mode()&os.ModeCharDevice != 0 {
		return nothing()
	}
	max := g.Limits.MaxText
	raw, ready := readWithTimeout(entry, max+1, textWait(required))
	if !ready {
		return nothing()
	}
	if len(raw) > max {
		return nil, &grammar.UsageError{Reason: fmt.Sprintf("text too long (%d bytes at most)", max), Command: cmd.Name}
	}
	text := decodeInput(raw, entryPages())
	if strings.TrimSpace(text) == "" {
		return nothing()
	}
	return &text, nil
}

// writeFromFile: the command to copy, which sends the text of the file that
// `odea write --file` was given.
func writeFromFile(args map[string]any, file any) string {
	quoted := func(v any) string {
		t, apostrophe, safe := fmt.Sprint(v), `'\''`, "/._-"
		if runtime.GOOS == "windows" { // PowerShell
			apostrophe, safe = "''", `\/._-:`
		}
		if strings.IndexFunc(t, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(safe, r)
		}) < 0 {
			return t
		}
		return "'" + strings.ReplaceAll(t, "'", apostrophe) + "'"
	}
	line := fmt.Sprintf("odea write %v --text-file %s", args["thread"], quoted(file))
	if v := args["reply_to"]; v != nil {
		line += fmt.Sprintf(" --reply-to %v", v)
	}
	if v, ok := args["summary"].(string); ok && v != "" {
		line += " --summary " + quoted(v)
	}
	return line
}

// readWithTimeout: like `select` then `read` in Python. If nothing arrives
// (neither data nor end) within the delay, the input is not ready; otherwise
// we read up to the end (or max bytes).
func readWithTimeout(f *os.File, max int, timeout time.Duration) ([]byte, bool) {
	first := make(chan struct{})
	type result struct{ b []byte }
	end := make(chan result, 1)
	go func() {
		var all []byte
		buffer := make([]byte, 64*1024)
		reported := false
		for len(all) < max {
			n, err := f.Read(buffer[:min(len(buffer), max-len(all))])
			if !reported {
				close(first)
				reported = true
			}
			all = append(all, buffer[:n]...)
			if err != nil {
				break
			}
		}
		if !reported {
			close(first)
		}
		end <- result{all}
	}()
	select {
	case <-first:
	case <-time.After(timeout):
		return nil, false
	}
	return (<-end).b, true
}

// decodeReplace: Python's `bytes.decode("utf-8", "replace")`, which
// replaces each invalid "maximal subpart" with a single U+FFFD
// (strings.ToValidUTF8 would replace a whole run of invalid bytes with a
// single one).
func decodeReplace(b []byte) string {
	var s strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			s.WriteRune(utf8.RuneError)
			b = b[maximalSubPart(b):]
			continue
		}
		s.Write(b[:n])
		b = b[n:]
	}
	return s.String()
}

// maximalSubPart: the length of the valid start of a truncated UTF-8
// sequence (at least 1).
func maximalSubPart(b []byte) int {
	c := b[0]
	var n int
	low, high := byte(0x80), byte(0xbf)
	switch {
	case c >= 0xc2 && c <= 0xdf:
		n = 2
	case c == 0xe0:
		n, low = 3, 0xa0
	case c == 0xed:
		n, high = 3, 0x9f
	case c >= 0xe1 && c <= 0xef:
		n = 3
	case c == 0xf0:
		n, low = 4, 0x90
	case c == 0xf4:
		n, high = 4, 0x8f
	case c >= 0xf1 && c <= 0xf3:
		n = 4
	default:
		return 1
	}
	k := 1
	if len(b) > 1 && b[1] >= low && b[1] <= high {
		k = 2
		for k < n && k < len(b) && b[k] >= 0x80 && b[k] <= 0xbf {
			k++
		}
	}
	return k
}
