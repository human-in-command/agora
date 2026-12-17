package cursor

// A cursor-agent turn: `-p <prompt> --output-format json --workspace
// <repository> [--resume <session_id>] [--model <id>]`, which returns a JSON
// object `{"type":"result","subtype":"success","result":…,"session_id":…}`
// (measured).
//
// On Windows, the CLI is a `cursor-agent.cmd` (not in the PATH, resolved each
// time — never `versions\<v>\…`, which the automatic update changes) that passes
// to `powershell -File cursor-agent.ps1`, then to `node`. The text of a turn comes
// from Odea: it must never go through `cmd.exe` (the command line of a .cmd is
// interpreted there: `%VAR%`, `&`, quotes). The turn therefore goes through the
// neighboring `cursor-agent.ps1`, called by a FIXED powershell command that reads
// each argument from an environment variable: no Odea text enters an interpreted
// command line. What remains are the straight quotes, which powershell 5.1 passes
// badly to `node` (the argument would be cut, its pieces read as options): they
// are replaced by typographic quotes. No option is added beyond these and those of
// the machine configuration. Each turn carries `--force` and `--approve-mcps`
// (full bypass, like Claude Code and ZCode). `--trust` only comes from the
// connector, for a repository under a confirmed root and ticked in Odea
// (Tour.Trust), and stays refused in the configuration. Never `--mode`: every
// spawned session works as a full agent.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// Turn: what a turn asks of the CLI.
type Turn struct {
	Invite     string
	Folder     string
	Resumption string   // the session_id to resume; "": a new conversation
	Args       []string // those of the machine configuration (outils.cursor-agent.args)
	// Trust: the repository is under a confirmed root and ticked in Odea: `--trust`.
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

// cleanPrompt: the prompt as it goes out. Never a leading `-` (the CLI would
// read it as an option); on Windows, neither a straight quote nor a trailing
// backslash (see the header). It cuts nothing (the limit is enforced before,
// prompt.go).
func cleanPrompt(text, goos string) string {
	t := strings.ReplaceAll(text, "\x00", "")
	if strings.TrimSpace(t) == "" {
		t = "Session opened from Odea."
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
			"(--trust comes only from confirmed roots in Odea)", x)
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
	env := [][2]string{{"ODEA_CURSOR_PS1", bin[:len(bin)-len(ext)] + ".ps1"}}
	call := []string{"&", "$env:ODEA_CURSOR_PS1"}
	for n, a := range args {
		k := "ODEA_CURSOR_A" + strconv.Itoa(n)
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
// ErrNoJSONResult: the turn's output carried no result event — the cause, when
// there is one, is on stderr.
var ErrNoJSONResult = errors.New("no JSON result")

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
			return "", text, fmt.Errorf("%s", turnspine.Summary(text, r.Subtype))
		}
		if !ConversationRe.MatchString(r.SessionID) {
			return "", text, fmt.Errorf("unreadable session_id in result")
		}
		return r.SessionID, text, nil
	}
	return "", "", fmt.Errorf("%w (%s)", ErrNoJSONResult, turnspine.Summary(output, "empty output"))
}

// trimModelList (pure): the stderr of an unknown model ends with the list of
// the provider's available models; keep the sentence itself ("Cannot use this
// model: …") and drop the list — it fills the whole message.
func trimModelList(errs string) string {
	if !strings.Contains(strings.ToLower(errs), "cannot use this model") {
		return errs
	}
	lines := strings.Split(errs, "\n")
	for i, l := range lines {
		if j := strings.Index(l, "Available models:"); j >= 0 {
			lines[i] = strings.TrimSpace(l[:j])
		}
	}
	return strings.Join(lines, "\n")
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
