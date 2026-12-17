package dsh

// A dsh turn and the parsing of what dsh writes.
//
// One turn is one process:
//
//	dsh headless --patch <model.patch.yml> --json --permission-mode workspace-write \
//	   [--session-id <id>] "<task>"
//
// The launcher flags (`--patch`) come right after the profile name, before
// the headless app's own flags (`--json`, …) — the launcher hands everything
// after its first unknown token to the app, which does not know `--patch`.
// stdout carries the NDJSON run events, stderr the diagnostics; the process
// exits 0 when the task completed, 1 on error (the failure is also in the
// `final` event, with a structured `reason.error{code,status}`).
//
// The first turn runs WITHOUT `--session-id` (an unknown id is an error): the
// session id is the `sessionId` of the first `session` event. The durable
// state lives in $DSH_HOME: the session log under sessions/<project-key>/
// <id>/ and a plain-JSON projection under
// storages/session_projcache/sessions/<id>.json (tokens, context, model —
// read there, never estimated).

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/tools/turnspine"
)

// Turn: what a turn asks of the `dsh` CLI.
type Turn struct {
	Invite    string   // the prompt (the batch of messages)
	Folder    string   // working directory (the session never changes it)
	SessionID string   // dsh session id (`--session-id`); "" on the first turn
	Patch     string   // `--patch` overlay file (the model); "": dsh's own default
	Args      []string // extra args from the machine configuration / the spawn
}

// placedOptions: options the connector sets on each turn; stripped when also
// present in the machine `args` / spawn args.
var placedOptions = []string{
	"--json", "--session-id", "--permission-mode", "--approval-policy",
	"--add-dir", "--patch", "--profile", "--help", "-h",
}

// takesValue: the placed options that consume the next token.
var takesValue = map[string]bool{
	"--session-id": true, "--permission-mode": true, "--approval-policy": true,
	"--add-dir": true, "--patch": true, "--profile": true,
}

func argsWithoutPlaced(args []string) []string {
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if !slicesContains(placedOptions, name) {
			out = append(out, a)
			continue
		}
		if takesValue[name] && !equal && n+1 < len(args) && !strings.HasPrefix(args[n+1], "-") {
			n++
		}
	}
	return out
}

func slicesContains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// DshCommand (pure): validates and constructs the CLI argv for a turn (POSIX
// form; on Windows the command goes through powershell, see wrapCommand).
func DshCommand(goos, bin string, t Turn) ([]string, error) {
	if t.SessionID != "" && !SessionIDRe.MatchString(t.SessionID) {
		return nil, fmt.Errorf("unreadable dsh session id %q", t.SessionID)
	}
	if n, max := turnspine.PromptSize(t.Invite, goos), turnspine.MaxPrompt(goos); n > max {
		return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, turnspine.PromptUnit(goos), max, goos)
	}
	argv := []string{bin, "headless"}
	if t.Patch != "" {
		argv = append(argv, "--patch", t.Patch)
	}
	argv = append(argv, "--json", "--permission-mode", "workspace-write")
	if t.SessionID != "" {
		argv = append(argv, "--session-id", t.SessionID)
	}
	argv = append(argv, argsWithoutPlaced(t.Args)...)
	return append(argv, turnspine.CleanPrompt(t.Invite)), nil
}

// -- the NDJSON event stream (stdout of `dsh headless --json`) ------------------------------

// usage: the provider-reported usage of one step (step_end). cacheRead is
// separate from input (verified on recorded output).
type usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}

// Result: what a turn's event stream says.
type Result struct {
	Session    string // the first `session` event's sessionId
	Cwd        string
	Text       string // last `text` event (the final answer)
	Usage      usage  // summed over the turn's step_end events
	LastTool   string // last tool_call tool (activity detail)
	LastPhase  string // last status phase (activity detail)
	Provider   string // from the structured error / the projection fallback
	ErrMessage string
	ErrCode    string // structured code of the failure ("RATE_LIMIT", …)
	ErrStatus  int    // structured HTTP-like status, when the output carries one
	// outcome: the last word of the turn — "ok", "error" (last writer wins:
	// dsh retries internally, the final event decides).
	outcome string
	// sawFinal: a `final` or pre-run `error` event closed the turn. dsh always
	// ends a run with one of them: without it the turn did NOT finish,
	// whatever the exit code (a killed or silently-stopped process included).
	sawFinal bool
}

type streamEvent struct {
	Type string `json:"type"`
	// session
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	// status
	Phase  string  `json:"phase"`
	Turn   int     `json:"turn"`
	Usage  *usage  `json:"usage"`
	Reason *reason `json:"reason"`
	// text / thinking
	Text string `json:"text"`
	// tool_call
	CallID string `json:"callId"`
	Tool   string `json:"tool"`
	// error (pre-run)
	Message string `json:"message"`
}

type reason struct {
	Kind  string       `json:"kind"`
	Error *streamError `json:"error"`
}

type streamError struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
}

// ParseEvents (pure): parses the stdout of one `dsh headless --json` turn
// (NDJSON, one event per line; non-JSON lines are ignored).
func ParseEvents(output string) Result {
	var r Result
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev streamEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Type == "" {
			continue
		}
		applyEvent(&r, &ev)
	}
	return r
}

// applyEvent: folds one stream event into the result.
func applyEvent(r *Result, ev *streamEvent) {
	switch ev.Type {
	case "session":
		if r.Session == "" {
			r.Session, r.Cwd = ev.SessionID, ev.Cwd
		}
	case "status":
		if ev.Phase != "" {
			r.LastPhase = ev.Phase
		}
		if ev.Usage != nil {
			addUsage(&r.Usage, ev.Usage)
		}
		if ev.Reason != nil {
			applyReason(r, ev.Reason)
		}
	case "text":
		if ev.Text != "" {
			r.Text = ev.Text
		}
	case "tool_call":
		if ev.Tool != "" {
			r.LastTool = ev.Tool
		}
	case "final":
		r.sawFinal = true
		if ev.Reason != nil {
			applyReason(r, ev.Reason)
		}
		if ev.Text != "" {
			r.Text = ev.Text
		}
	case "error":
		// a pre-run error (unknown --session-id, …): the turn is closed, failed
		r.sawFinal = true
		r.outcome = "error"
		r.ErrMessage = ev.Message
	}
}

// applyReason: the turn/step reason decides the outcome (last writer wins).
func applyReason(r *Result, re *reason) {
	switch re.Kind {
	case "completed":
		r.outcome = "ok"
	case "error":
		r.outcome = "error"
		if re.Error != nil {
			r.ErrMessage = re.Error.Message
			r.ErrCode = re.Error.Code
			r.ErrStatus = re.Error.Status
		}
	}
}

// addUsage: accumulates one step's usage (cache read stays out of input).
func addUsage(t *usage, u *usage) {
	if u == nil {
		return
	}
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.CacheReadTokens += u.CacheReadTokens
	t.CacheWriteTokens += u.CacheWriteTokens
	t.TotalTokens += u.TotalTokens
}

// Err: non-nil when the turn did not complete cleanly. The output decides:
// dsh always closes a run with a `final` (or pre-run `error`) event — without
// one the turn did not finish, whatever the exit code.
func (r Result) Err() error {
	if r.outcome == "error" {
		if r.ErrMessage != "" {
			return fmt.Errorf("dsh: %s", summary(r.ErrMessage, "error"))
		}
		return errors.New("dsh: turn ended on an error")
	}
	if !r.sawFinal {
		return errors.New("dsh: no final event in the output: the turn did not finish " +
			"(killed mid-turn, or a Node too old stopped dsh without a word)")
	}
	return nil
}

// RateLimited: the turn FAILED on a provider 429 — only the structured
// `status` of the error decides, never the prose.
func (r Result) RateLimited() bool {
	return r.outcome == "error" && r.ErrStatus == 429
}

// QuotaWindow (pure): maps a rate-limited turn to the Odea (window, resumeAt).
func (r Result) QuotaWindow(now time.Time) (window string, resumed time.Time, report bool) {
	if !r.RateLimited() {
		return "", time.Time{}, false
	}
	s := strings.ToLower(r.ErrMessage)
	switch {
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		return "jour", NextUTCMidnight(now), true
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient"):
		return "cycle", NextUTCMidnight(now), true
	default:
		// Transient upstream 429 (shared free pool): mark saturated briefly.
		return "5h", now.Add(5 * time.Minute), true
	}
}
