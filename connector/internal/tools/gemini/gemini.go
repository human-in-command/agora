package gemini

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// Tool: the agent_type (the server's `gemini` sheet).
const Tool = "gemini"

// DefaultModel: the model of a spawn that asks for none. The human's decision:
// Neon is the true equivalent of Sonnet in the middle of the Gemini 4 range
// (Argon, an outdated initial version, is removed).
const DefaultModel = "gemini-4-neon-medium"

var (
	// VersionRe: a version as agy returns it (`1.5.14`).
	VersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._+~-]{0,39}$`)
	// ConversationRe: a session key (the job) or a conversation_id (uuid).
	ConversationRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{7,63}$`)
)

// ConversationsFolder: where agy stores a conversation (`<id>.db`, measured).
func ConversationsFolder(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
}

// linkAfterResume: agy resumes `--conversation <id>`, or, if it no longer knows
// it, opens a new one WITHOUT saying so other than through a warning (measured).
// The returned identifier is authoritative: the new one is attached (the next
// resume will take that one), and the loss of context goes to the log.
func (a *Agent) linkAfterResume(c *conversation, resumed, conv string) {
	if conv == "" || conv == resumed {
		return
	}
	a.journal("conversation %s: agy no longer knew %s and opened a new one (%s), without prior context",
		c.Key, resumed, conv)
	a.attach(c, conv, "new conversation opened by agy on resume")
}

// Gaps: contract.ToolGaps — what agy says differently from Agora for a
// spawned session: welcome sheet, rules and brief reach it as a user's query, and
// nobody reads the screen; the session runs held in `agy acp` (its `run_command`
// background tasks survive between turns without blocking its reception).
func (*Agent) Gaps() []contract.Gap {
	return []contract.Gap{
		{When: contract.GapLaunched,
			Instruction: "your first message arrives as a user request",
			Reading: "it comes from Agora, not from a human in front of the screen: reach the human with `agora ask`, " +
				"a thread with `agora write`, then end your turn with \"Done.\""},
		{When: contract.GapAlways,
			Instruction: "the `schedule` tool (agy's internal timer or cron) to remind yourself later",
			Reading: "prefer `agora wake`, persisted by Agora (survives a restart or handoff); " +
				"your `run_command` background tasks survive between turns without blocking your session, end your turn with \"Done.\" after `agora write`"},
	}
}

// firstFile: the first candidate that is a file.
func firstFile(candidates []string) string {
	for _, c := range candidates {
		if c != "" && machine.IsRegularFile(c) {
			return c
		}
	}
	return ""
}

// versionCache: the version read from a binary, kept as long as the binary does
// not change (one hour at most).
type versionCache struct {
	binary  string
	modTime time.Time
	readOne time.Time
	version string
}

func (v *versionCache) read(binary string, read func() string) string {
	st, err := os.Stat(binary)
	if err != nil {
		return ""
	}
	if v.binary == binary && v.modTime.Equal(st.ModTime()) && time.Since(v.readOne) < time.Hour {
		return v.version
	}
	v.binary, v.modTime, v.readOne, v.version = binary, st.ModTime(), time.Now(), read()
	return v.version
}

// versionOf: `<binary> --version`, the first line if it is a version.
func versionOf(binary string) string {
	cmd, end := machine.CommandWithTimeout(20*time.Second, binary, "--version")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	if l := strings.Fields(string(out)); len(l) > 0 && VersionRe.MatchString(l[0]) {
		return l[0]
	}
	return ""
}

// search: `nom` in the PATH, "" otherwise.
func search(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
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

// endErrors: the error output reduced to one line: the first and last useful
// lines (the title and the remedy of a CLI refusal), without color or frame, each
// bounded. "": nothing useful.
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

// exitCode: how a process ended ("code 0", "code 2", otherwise the end error:
// a signal…), for the log.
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

// withErrors: an error completed with the end of the error output.
func withErrors(err error, errs string) error {
	if f := endErrors(errs); f != "" {
		return fmt.Errorf("%v; stderr: %s", err, f)
	}
	return err
}
