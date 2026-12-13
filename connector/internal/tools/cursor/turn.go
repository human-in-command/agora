package cursor

// A cursor-agent turn: `-p <prompt> --output-format json --workspace
// <repository> [--resume <session_id>] [--model <id>]`, which returns a JSON
// object `{"type":"result","subtype":"success","result":…,"session_id":…}`
// (measured).
//
// On Windows, the CLI is a `cursor-agent.cmd` (not in the PATH, resolved each
// time — never `versions\<v>\…`, which the automatic update changes) that passes
// to `powershell -File cursor-agent.ps1`, then to `node`. The text of a turn comes
// from Agora: it must never go through `cmd.exe` (the command line of a .cmd is
// interpreted there: `%VAR%`, `&`, quotes). The turn therefore goes through the
// neighboring `cursor-agent.ps1`, called by a FIXED powershell command that reads
// each argument from an environment variable: no Agora text enters an interpreted
// command line. What remains are the straight quotes, which powershell 5.1 passes
// badly to `node` (the argument would be cut, its pieces read as options): they
// are replaced by typographic quotes. No option is added beyond these and those of
// the machine configuration. Each turn carries `--force` and `--approve-mcps`
// (full bypass, like Claude Code and ZCode). `--trust` only comes from the
// connector, for a repository under a confirmed root and ticked in Agora
// (Tour.Trust), and stays refused in the configuration. Never `--mode`: every
// spawned session works as a full agent.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Turn: what a turn asks of the CLI.
type Turn struct {
	Invite     string
	Folder     string
	Resumption string   // the session_id to resume; "": a new conversation
	Args       []string // those of the machine configuration (outils.cursor-agent.args)
	// Trust: the repository is under a confirmed root and ticked in Agora: `--trust`.
	Trust bool
	// Model: that of the spawn, on each turn of the conversation (`--model`);
	// empty: the CLI default.
	Model string
}

// forbiddenOptions: never in the machine configuration. `--trust` only comes
// from the connector's judgement.
var forbiddenOptions = []string{"--trust"}

// placedOptions: the bypass of each turn. The connector sets them itself;
// finding them, or their aliases, in the configuration does not pass them a second
// time.
var placedOptions = []string{"--approve-mcps", "--yolo", "--force", "-f"}

// forbiddenOption: the first forbidden option of `args` ("": none).
func forbiddenOption(args []string) string {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		for _, x := range forbiddenOptions {
			if name == x {
				return a
			}
		}
	}
	return ""
}

// maxPrompt: the limit of a prompt, according to the machine's system. On
// Windows, 20,000 characters: AgentCommand passes each argument through an
// environment variable, whose value holds 32,767 characters (limit of the Windows
// environment, that of a command line too). Elsewhere, 120,000 bytes: Linux limits
// each argument of an exec to MAX_ARG_STRLEN, 131,072 bytes (32 pages of 4 KiB).
// What exceeds it does not go out silently cut: the first prompt and the batches
// of messages are bounded before (prompt.go), AgentCommand refuses the rest.
func maxPrompt(goos string) int {
	if goos == "windows" {
		return 20_000
	}
	return 120_000
}

// promptSize: the measure of a text with respect to maxPrompt — characters on
// Windows, bytes elsewhere.
func promptSize(text, goos string) int {
	if goos == "windows" {
		return utf8.RuneCountInString(text)
	}
	return len(text)
}

// promptUnit: the unit of promptSize, for the log.
func promptUnit(goos string) string {
	if goos == "windows" {
		return "car."
	}
	return "octets"
}

// startThatHolds: the longest start of `texte` that measures `n` at most
// (promptSize), cut between two characters; "" if n <= 0.
func startThatHolds(text string, n int, goos string) string {
	if n <= 0 {
		return ""
	}
	if promptSize(text, goos) <= n {
		return text
	}
	if goos == "windows" {
		return string([]rune(text)[:n])
	}
	i := n
	for i > 0 && !utf8.RuneStart(text[i]) {
		i--
	}
	return text[:i]
}

// cleanPrompt: the prompt as it goes out. Never a leading `-` (the CLI would
// read it as an option); on Windows, neither a straight quote nor a trailing
// backslash (see the header). It cuts nothing (the limit is enforced before,
// prompt.go).
func cleanPrompt(text, goos string) string {
	t := strings.ReplaceAll(text, "\x00", "")
	if strings.TrimSpace(t) == "" {
		t = "Session opened from Agora."
	}
	if strings.HasPrefix(strings.TrimSpace(t), "-") {
		t = "Consigne : " + t
	}
	if goos == "windows" {
		t = strings.ReplaceAll(t, `"`, "”")
		if strings.HasSuffix(t, `\`) {
			t += " "
		}
	}
	return t
}

// argsWithoutBypass: the configuration, without the options the connector already
// sets, nor `--mode` and its value (no more modes, even from the machine
// configuration).
func argsWithoutBypass(args []string) []string {
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if slices.Contains(placedOptions, name) {
			continue
		}
		if name == "--mode" {
			if !equal {
				n++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// turnArgs: the CLI arguments, in the measured order.
func turnArgs(t Turn, goos string) []string {
	a := []string{"-p", cleanPrompt(t.Invite, goos), "--output-format", "json", "--workspace", t.Folder,
		"--force", "--approve-mcps"}
	if t.Trust {
		a = append(a, "--trust")
	}
	if t.Resumption != "" {
		a = append(a, "--resume", t.Resumption)
	}
	if t.Model != "" {
		a = append(a, "--model", t.Model)
	}
	return append(a, argsWithoutBypass(t.Args)...)
}

// AgentCommand: the command line of a turn, and the variables it reads
// (Windows only: arguments go through the environment there).
func AgentCommand(goos, bin string, t Turn) ([]string, [][2]string, error) {
	if x := forbiddenOption(t.Args); x != "" {
		return nil, nil, fmt.Errorf("option %s refused in tools.cursor-agent.args "+
			"(--trust comes only from confirmed roots in Agora)", x)
	}
	if t.Model != "" && !modelRe.MatchString(t.Model) {
		return nil, nil, fmt.Errorf("unreadable model %q for cursor-agent", t.Model)
	}
	if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
		return nil, nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, promptUnit(goos), max, goos)
	}
	args := turnArgs(t, goos)
	if goos != "windows" {
		return append([]string{bin}, args...), nil, nil
	}
	ext := bin[len(bin)-len(extension(bin)):]
	if !strings.EqualFold(ext, ".cmd") {
		return nil, nil, fmt.Errorf("cursor-agent expected as .cmd on Windows (%s)", bin)
	}
	env := [][2]string{{"AGORA_CURSOR_PS1", bin[:len(bin)-len(ext)] + ".ps1"}}
	call := []string{"&", "$env:AGORA_CURSOR_PS1"}
	for n, a := range args {
		k := "AGORA_CURSOR_A" + strconv.Itoa(n)
		env = append(env, [2]string{k, a})
		call = append(call, "$env:"+k)
	}
	argv := []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", strings.Join(call, " ") + "; exit $LASTEXITCODE"}
	return argv, env, nil
}

// extension: `.cmd` of a Windows or POSIX path ("": none).
func extension(p string) string {
	b := anyBase(p)
	if i := strings.LastIndexByte(b, '.'); i > 0 {
		return b[i:]
	}
	return ""
}

// readResult: the session_id and the text returned by a turn; error if the CLI
// did not return a success (with what it said).
func readResult(output string) (key, text string, err error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for n := len(lines) - 1; n >= 0; n-- {
		l := strings.TrimSpace(lines[n])
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var r struct {
			Type      string `json:"type"`
			Subtype   string `json:"subtype"`
			IsError   bool   `json:"is_error"`
			Result    any    `json:"result"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(l), &r) != nil || r.Type != "result" {
			continue
		}
		text = strings.TrimSpace(fmt.Sprint(r.Result))
		if r.Result == nil {
			text = ""
		}
		if r.Subtype != "success" || r.IsError {
			return "", text, fmt.Errorf("cursor-agent : %s", summary(text, r.Subtype))
		}
		if !ConversationRe.MatchString(r.SessionID) {
			return "", text, fmt.Errorf("cursor-agent: unreadable session_id in result")
		}
		return r.SessionID, text, nil
	}
	return "", "", fmt.Errorf("cursor-agent: no JSON result (%s)", summary(output, "empty output"))
}

// OutOfCreditSign (pure): does a cursor-agent error or output carry a sign of
// an exhausted Cursor plan, quota, or rate limit?
func OutOfCreditSign(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{
		"hit your limit",
		"usage limit",
		"spending limit",
		"monthly limit",
		"plan limit",
		"quota exceeded",
		"insufficient_quota",
		"insufficient quota",
		"out of credit",
		"credit balance",
		"rate_limit_error",
		"rate limit exceeded",
		"rate-limited",
		"too many requests",
		"resource_exhausted",
		"http 429",
		"status 429",
		"code 429",
		"error 429",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// summary: a short line, for a log or an action detail.
func summary(s, fallback string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return fallback
	}
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

// reAnsi: the color and title sequences of a terminal.
var reAnsi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)?`)

// frame: what frames a CLI message (boxes, borders).
const frame = "│┃║|╭╮╰╯┌┐└┘╔╗╚╝─━═ \t"

// endErrors: the error output of a turn reduced to one line: the first and last
// useful lines (the title and the remedy of a CLI refusal), without color or
// frame, each bounded. "": nothing useful.
func endErrors(s string) string {
	var useful []string
	for _, l := range strings.Split(reAnsi.ReplaceAllString(s, ""), "\n") {
		l = strings.Trim(strings.TrimSpace(l), frame)
		if strings.IndexFunc(l, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			useful = append(useful, summary(l, ""))
		}
	}
	switch len(useful) {
	case 0:
		return ""
	case 1:
		return useful[0]
	}
	return useful[0] + " … " + useful[len(useful)-1]
}

// exitCode: how a turn's process ended ("code 0", "code 2", otherwise the
// end error: a signal…), for the log.
func exitCode(err error) string {
	var ee *exec.ExitError
	switch {
	case err == nil:
		return "code 0"
	case errors.As(err, &ee) && ee.ExitCode() >= 0:
		return fmt.Sprintf("code %d", ee.ExitCode())
	}
	return err.Error()
}

// withErrors: the error of a turn, completed with the end of its error output.
func withErrors(err error, errs string) error {
	if f := endErrors(errs); f != "" {
		return fmt.Errorf("%v; stderr: %s", err, f)
	}
	return err
}

// currentTurn: a started turn (replaceable by tests).
type currentTurn interface {
	Finished() <-chan struct{}
	// Result: the standard output, and the end error (non-zero code…), once Finished is
	// closed.
	Result() (string, error)
	// Errors: the end of the error output, once Finished is closed.
	Errors() string
	// Active: the turn's process is still running (Finished can be late on a process that
	// has already exited; a zombie is not in progress).
	Active() bool
	// Stop: the turn's tree killed (the CLI's node and its worker).
	Stop() error
}

// boundedBuffer: the kept output, at most `max` bytes (the JSON result is the last
// line: the end is kept).
type boundedBuffer struct {
	mu  sync.Mutex
	b   bytes.Buffer
	max int
}

func (t *boundedBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b.Write(p)
	if t.b.Len() > t.max {
		rest := append([]byte(nil), t.b.Bytes()[t.b.Len()-t.max:]...)
		t.b.Reset()
		t.b.Write(rest)
	}
	return len(p), nil
}

func (t *boundedBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.b.String()
}

type turnProcess struct {
	cmd        *exec.Cmd
	output     *boundedBuffer
	errs       *boundedBuffer
	outputPath string
	errorsPath string
	done       chan struct{}
	err        error
}

// outputsWait: after the turn's process exits, how long we still wait for its
// outputs (a grandchild that inherited them would keep them open) before observing
// its end.
var outputsWait = 5 * time.Second

// startTurn: the started turn, followed until its end.
func startTurn(argv []string, folder string, env []string) (currentTurn, error) {
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir, c.Env = folder, env
	c.WaitDelay = outputsWait
	t := &turnProcess{cmd: c, output: &boundedBuffer{max: 1 << 20}, errs: &boundedBuffer{max: 64 << 10},
		done: make(chan struct{})}
	c.Stdout, c.Stderr = t.output, t.errs
	prepareTree(c)
	if err := c.Start(); err != nil {
		return nil, err
	}
	go func() {
		t.err = c.Wait()
		close(t.done)
	}()
	return t, nil
}

// startTurnOnFiles: like startTurn, but the output goes into files.
// The process holds them itself: they stay readable if the connector dies. The
// memory buffer is no longer used.
func startTurnOnFiles(argv []string, folder string, env []string, output, errs string) (currentTurn, error) {
	so, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	se, err := os.OpenFile(errs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		so.Close()
		return nil, err
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir, c.Env = folder, env
	c.Stdout, c.Stderr = so, se
	t := &turnProcess{cmd: c, outputPath: output, errorsPath: errs, done: make(chan struct{})}
	prepareTree(c)
	if err := c.Start(); err != nil {
		so.Close()
		se.Close()
		os.Remove(output)
		os.Remove(errs)
		return nil, err
	}
	// The child has its own descriptors: we close ours.
	so.Close()
	se.Close()
	go func() {
		t.err = c.Wait()
		if c.Process != nil {
			waitWriters(c.Process.Pid)
		}
		close(t.done)
	}()
	return t, nil
}

func (t *turnProcess) Finished() <-chan struct{} { return t.done }

func (t *turnProcess) Result() (string, error) {
	<-t.done
	if t.outputPath != "" {
		return readQueue(t.outputPath, 1<<20), t.err
	}
	return t.output.String(), t.err
}

func (t *turnProcess) Errors() string {
	<-t.done
	if t.errorsPath != "" {
		return readQueue(t.errorsPath, 64<<10)
	}
	return t.errs.String()
}

// Fingerprint: the leader's pid and the output files, so that a restarted
// connector finds this turn again.
func (t *turnProcess) Fingerprint() (int, string, string) {
	pid := 0
	if t.cmd != nil && t.cmd.Process != nil {
		pid = t.cmd.Process.Pid
	}
	return pid, t.outputPath, t.errorsPath
}

// Active: the turn's process is still running. Finished closed, or the leader already
// exited (zombie): no. Outside Windows, a child of the group is not enough if the
// leader has exited.
func (t *turnProcess) Active() bool {
	select {
	case <-t.done:
		return false
	default:
	}
	return activeTree(t.cmd)
}

// Stop: the turn's process is ours and has not been waited for: its pid
// cannot have been reused.
func (t *turnProcess) Stop() error {
	select {
	case <-t.done:
		return nil
	default:
	}
	return stopTree(t.cmd, t.done)
}
