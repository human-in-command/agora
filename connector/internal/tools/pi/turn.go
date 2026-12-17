package pi

// A Pi turn and the parsing of what Pi writes.
//
// One turn is one process, `pi --mode json … -- <prompt>`: stdout carries the
// session header then one JSON object per line (the JSON event stream, the
// same shapes as RPC mode), stderr carries diagnostics, and the process exits 0
// even when the turn failed — the failure is read in the events.
//
// The session file (JSONL, one entry per line) is the durable state: the
// header gives the session id and cwd, the `message` entries carry the
// messages with their `usage`, the `usage` entries the model-attributed usage
// outside messages, the `model_change` / `thinking_level_change` entries the
// active model and thinking level. Totals and context fill are read there,
// never estimated.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Turn: what a turn asks of the `pi` CLI.
type Turn struct {
	Invite     string   // the prompt (the batch of messages)
	Folder     string   // working directory (the session never changes it)
	SessionID  string   // Pi session id (`--session-id`): resumes it or creates it
	SessionDir string   // `--session-dir`: the connector's own session store
	Args       []string // extra args from the machine configuration / the spawn
	Model      string   // `provider/modelId` (`--model`); "": Pi's own default
	Thinking   string   // `--thinking` level; "": Pi's own default
}

// placedOptions: options the connector sets on each turn; stripped when also
// present in the machine `args` / spawn args.
var placedOptions = []string{
	"--mode", "--print", "-p", "--no-approve", "-a", "--approve", "-na",
	"--session-dir", "--session-id", "--session", "--continue", "-c", "--resume", "-r",
	"--fork", "--no-session", "--agent-dir", "--model", "--provider", "--thinking",
	"--tools", "-t", "--exclude-tools", "-xt", "--no-tools", "-nt", "--no-builtin-tools", "-nbt",
	"--name", "--offline", "--verbose",
}

// thinkingLevels: the `--thinking` values Pi accepts.
var thinkingLevels = map[string]bool{
	"off": true, "minimal": true, "low": true, "medium": true,
	"high": true, "xhigh": true, "max": true,
}

func maxPrompt(goos string) int {
	if goos == "windows" {
		return 20_000
	}
	return 120_000
}

func promptSize(text, goos string) int {
	if goos == "windows" {
		return utf8.RuneCountInString(text)
	}
	return len(text)
}

func promptUnit(goos string) string {
	if goos == "windows" {
		return "car."
	}
	return "bytes"
}

// cleanPrompt: non-empty, NUL-free, never starting with `-` (never parsed as
// an option).
func cleanPrompt(text string) string {
	t := strings.ReplaceAll(text, "\x00", "")
	if strings.TrimSpace(t) == "" {
		t = "Session opened from Odea."
	}
	if strings.HasPrefix(strings.TrimSpace(t), "-") {
		t = "Instruction: " + t
	}
	return t
}

func argsWithoutPlaced(args []string) []string {
	takesValue := map[string]bool{
		"--mode": true, "--print": false, "--session-dir": true, "--session-id": true,
		"--session": true, "--resume": false, "--fork": true, "--agent-dir": true,
		"--model": true, "--provider": true, "--thinking": true, "--tools": true,
		"--exclude-tools": true, "--name": true,
	}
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

func hasArg(args []string, flag string) bool {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if name == flag {
			return true
		}
	}
	return false
}

// turnArgs: builds the CLI arguments of a turn (POSIX form; on Windows the
// command goes through powershell, see commandFor).
func turnArgs(t Turn) []string {
	a := []string{
		"--mode", "json",
		"--no-approve",
		"--session-dir", t.SessionDir,
		"--session-id", t.SessionID,
	}
	if t.Model != "" {
		a = append(a, "--model", t.Model)
	}
	if t.Thinking != "" && thinkingLevels[t.Thinking] {
		a = append(a, "--thinking", t.Thinking)
	}
	extra := argsWithoutPlaced(t.Args)
	return append(a, extra...)
}

// PiCommand (pure): validates and constructs the CLI argv for a turn.
func PiCommand(goos, bin string, t Turn) ([]string, error) {
	if t.SessionID == "" || !KeyRe.MatchString(t.SessionID) {
		return nil, fmt.Errorf("unreadable pi session id %q", t.SessionID)
	}
	if t.Model != "" {
		if err := ModelAllowed(t.Model); err != nil {
			return nil, err
		}
	}
	if t.Thinking != "" && !thinkingLevels[t.Thinking] {
		return nil, fmt.Errorf("unreadable thinking level %q for pi", t.Thinking)
	}
	if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
		return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, promptUnit(goos), max, goos)
	}
	argv := append([]string{bin}, turnArgs(t)...)
	argv = append(argv, "--", cleanPrompt(t.Invite))
	return argv, nil
}

// -- the JSON event stream (stdout of --mode json) -----------------------------------------

// usage: the provider-reported usage of one assistant message. `input` is the
// fresh input only: cached tokens are NOT inside it, they are `cacheRead`
// apart (verified on recorded output: {input:225, cacheRead:1280}).
type usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Total      int64 `json:"totalTokens"`
}

// contextTokens (pure): the context size of one LLM call, the same formula Pi
// uses (calculateContextTokens): totalTokens when present, else the sum.
func contextTokens(u usage) int64 {
	if u.Total > 0 {
		return u.Total
	}
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}

// Result: what a turn's event stream says.
type Result struct {
	Session    string // session header id
	Cwd        string
	Model      string // `provider/modelId` of the last assistant message
	Provider   string
	Thinking   string
	Text       string // last assistant text
	Usage      usage  // summed over the turn's assistant messages
	Requests   int64
	LastTool   string // last tool_execution_start toolName (activity detail)
	ErrMessage string
	ErrStatus  int // structured code, when the output carries one
	Settled    bool
	Aborted    bool
	// outcome: the last word of the turn — "ok", "error", "aborted", ""
	// (a 429 followed by a successful retry is a success: last writer wins).
	outcome string
}

type streamEvent struct {
	Type string `json:"type"`
	// session header
	ID  string `json:"id"`
	Cwd string `json:"cwd"`
	// message_start / message_end
	Message *streamMessage `json:"message"`
	// auto_retry_start / auto_retry_end
	Attempt      int    `json:"attempt"`
	Success      *bool  `json:"success"`
	ErrorMessage string `json:"errorMessage"`
	FinalError   string `json:"finalError"`
	// agent_settled
	Aborted *bool `json:"aborted"`
	// tool_execution_start
	ToolName string `json:"toolName"`
}

type streamMessage struct {
	Role          string          `json:"role"`
	Content       json.RawMessage `json:"content"`
	Provider      string          `json:"provider"`
	Model         string          `json:"model"`
	Usage         *usage          `json:"usage"`
	StopReason    string          `json:"stopReason"`
	ErrorMessage  string          `json:"errorMessage"`
	ThinkingLevel string          `json:"thinkingLevel"`
}

// assistantText (pure): the text blocks of an assistant message's content.
func assistantText(raw json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

// ParseEvents (pure): parses the stdout of one `pi --mode json` turn (the
// session header then JSONL events; non-JSON lines are ignored).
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
		r.Session, r.Cwd = ev.ID, ev.Cwd
	case "message_end":
		applyMessageEnd(r, ev.Message)
	case "auto_retry_start":
		applyRetryStart(r, ev.ErrorMessage)
	case "auto_retry_end":
		applyRetryEnd(r, ev)
	case "agent_settled":
		r.Settled = true
		if ev.Aborted != nil {
			r.Aborted = *ev.Aborted
		}
	case "tool_execution_start":
		if ev.ToolName != "" {
			r.LastTool = ev.ToolName
		}
	}
}

// applyMessageEnd: the assistant message that ends a turn (or fails it).
func applyMessageEnd(r *Result, m *streamMessage) {
	if m == nil || m.Role != "assistant" {
		return
	}
	if m.StopReason == "error" || m.StopReason == "aborted" {
		r.outcome = m.StopReason
		if m.ErrorMessage != "" {
			r.ErrMessage = m.ErrorMessage
			r.ErrStatus = structuredCode(m.ErrorMessage)
		}
		return
	}
	r.outcome = "ok"
	if m.Usage != nil {
		addUsage(&r.Usage, m.Usage)
		r.Requests++
	}
	if m.Provider != "" || m.Model != "" {
		r.Provider = m.Provider
		r.Model = m.Model
		if m.Provider != "" {
			r.Model = m.Provider + "/" + m.Model
		}
	}
	if m.ThinkingLevel != "" {
		r.Thinking = m.ThinkingLevel
	}
	if t := assistantText(m.Content); t != "" {
		r.Text = t
	}
}

// applyRetryStart: a retry keeps the last error and its structured code.
func applyRetryStart(r *Result, msg string) {
	if msg == "" {
		return
	}
	r.ErrMessage = msg
	if c := structuredCode(msg); c != 0 {
		r.ErrStatus = c
	}
}

// applyRetryEnd: the retry verdict decides the final outcome.
func applyRetryEnd(r *Result, ev *streamEvent) {
	if ev.Success == nil {
		return
	}
	if *ev.Success {
		r.outcome = "ok"
		return
	}
	r.outcome = "error"
	if ev.FinalError != "" {
		r.ErrMessage = ev.FinalError
	}
	if c := structuredCode(r.ErrMessage); c != 0 {
		r.ErrStatus = c
	}
}

// codeRe: the structured status embedded in a provider error
// (`"429: {"code":429,…}"` — the prefix, or the JSON field).
var (
	codePrefixRe = regexp.MustCompile(`^([1-5][0-9][0-9])\s*:`)
	codeFieldRe  = regexp.MustCompile(`"code"\s*:\s*"?([0-9]{3})"?`)
)

// structuredCode (pure): the HTTP-like status the error text carries, 0 when
// it carries none (the text then speaks alone).
func structuredCode(msg string) int {
	if m := codePrefixRe.FindStringSubmatch(strings.TrimSpace(msg)); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	if m := codeFieldRe.FindStringSubmatch(msg); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

// Err: non-nil when the turn did not complete cleanly (last outcome decides:
// a 429 recovered by a retry is a success).
func (r Result) Err() error {
	switch r.outcome {
	case "error":
		if r.ErrMessage != "" {
			return fmt.Errorf("pi: %s", summary(r.ErrMessage, "error"))
		}
		return errors.New("pi: turn ended on an error")
	case "aborted":
		return errors.New("pi: turn aborted")
	}
	if r.Aborted {
		return errors.New("pi: turn aborted")
	}
	if r.Requests == 0 && r.Text == "" {
		return errors.New("pi: no assistant reply in the event stream")
	}
	return nil
}

// RateLimited: the turn FAILED on a provider 429 / quota refusal (a 429
// recovered by a retry is a success). Only the structured code the output
// carries decides — when there is none, the failure is a plain error, never
// a quota guessed from prose.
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
