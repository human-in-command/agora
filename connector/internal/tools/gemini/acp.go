package gemini

// Holding a Gemini conversation through `agy acp` (Agent Client Protocol,
// line-delimited JSON-RPC 2.0 over stdio).
//
// Why `agy acp` rather than a throwaway `agy -p` process per turn (measured on a
// Linux server, agy 1.5.14):
//   - Under `agy -p` (as under `--input-format stream-json`), a background task
//     started by `run_command` (`WaitMsBeforeAsync`, e.g. a GPU batch) holds the
//     end of the turn and the reading of `stdin` until the task ends: the session
//     stays deaf during the whole background execution.
//   - Under `agy acp --dangerously-skip-permissions`, `session/prompt` hands back
//     control as soon as the model has finished speaking, while keeping the
//     process alive: background tasks (`run_command`), subagents and timers go on
//     in the background, any new `session/prompt` is processed at once, and the
//     `PreToolUse` / `PostInvocation` hooks remain active.
//   - `session/resume` resumes an existing on-disk conversation without loss
//     (`~/.gemini/antigravity-cli/conversations/<id>.db`), including one created
//     earlier by `agy -p`.
//   - `session/update` (`usage_update`) gives the real context fill (`used`) at
//     each step, and the result of `session/prompt` carries the tokens consumed by
//     THIS turn (`inputTokens`, `outputTokens`, `thoughtTokens`,
//     `cachedReadTokens`, `cachedWriteTokens`).
//
// Isolation: one `agy acp` process per conversation, started with its own Odea
// identity (`ODEA_SESSION_ID`, `ODEA_SESSION_CODE`, `ODEA_GEMINI_JOB`). On
// Linux, it runs outside the connector's cgroup in a systemd scope through
// `agora __relais-gemini`: it survives updates and restarts of the connector,
// which re-adopts it at startup (`adopterRelaisACP`).

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

)

const (
	acpCallTimeout   = 45 * time.Second
	acpSocketTimeout = 5 * time.Second
	acpSocketStep    = 25 * time.Millisecond
	errACPSize       = 16 << 10
	acpSummaryText   = 4 << 10
)

// forbiddenOptions: never in the machine configuration.
var forbiddenOptions = []string{"--remote-control", "--remote-agent", "--project", "--new-project", "--sandbox",
	"--mode", "--input-format", "--output-format", "--conversation", "--continue", "-c", "--print", "-p", "--prompt",
	"-i", "--prompt-interactive"}

// placedOptions: the bypass of each session (a deliberate decision). The
// connector sets it itself; finding it in the configuration does not pass it a
// second time.
var placedOptions = []string{"--dangerously-skip-permissions"}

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

// argsWithoutBypass: the configuration, without the options the connector already
// sets.
func argsWithoutBypass(args []string) []string {
	var out []string
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if !slices.Contains(placedOptions, name) {
			out = append(out, a)
		}
	}
	return out
}

// ACPCommand: the arguments to start the ACP server of a session.
func ACPCommand(bin string, args []string) ([]string, error) {
	if strings.TrimSpace(bin) == "" {
		return nil, errors.New("empty agy binary")
	}
	if x := forbiddenOption(args); x != "" {
		return nil, fmt.Errorf("option %s refused in tools.gemini.args (connector manages its own flags)", x)
	}
	out := []string{bin, "acp", "--dangerously-skip-permissions"}
	return append(out, argsWithoutBypass(args)...), nil
}
