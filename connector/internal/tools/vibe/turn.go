package vibe

// A Mistral Vibe turn:
//
//	vibe --prompt <text> --output streaming --auto-approve --trust --workdir <repo>
//	     [--resume <uuid> | --model <alias> [--thinking <level>]]
//	     [--output-dir <dir>] [--max-price <dollars>] [extra args...]
//
// In Vibe 3.1.x, `--output streaming` writes one LLMMessage JSON object per
// line on stdout, and `--output-dir <dir>` writes `<dir>/export.json` (outcome,
// stop_reason, error, session_id, usage, cost_usd, steps, config) plus a copy
// of the session journal in `<dir>/session/` (`meta.json` with
// `stats.context_tokens`, the fill level after the last LLM call).
//
// When running against Vibe 2.22.x (where `--output-dir`, `--model`, and
// `--thinking` are absent), the adapter omits those flags, passes the model via
// `VIBE_ACTIVE_MODEL`, and reads session metadata from
// `$VIBE_HOME/logs/session/*/meta.json`.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Turn: what a turn asks of the `vibe` CLI.
type Turn struct {
	Invite               string
	Folder               string
	Resumption           string // Vibe session UUID to resume; "": new session
	Args                 []string
	Model                string
	Thinking             string // reasoning/thinking level (`low`, `medium`, `high`, ...)
	OutputDir            string // per-turn export directory (Vibe 3.x `--output-dir`)
	MaxPrice             string // optional `--max-price` cap from machine config
	SupportsModelFlag    bool
	SupportsOutputDir    bool
	SupportsThinkingFlag bool
}

// placedOptions: options set by the connector on each turn; stripped if also
// present in machine `args`.
var placedOptions = []string{
	"--prompt", "-p", "--prompt-file", "--output", "--output-dir",
	"--auto-approve", "--yolo", "--trust", "--workdir",
	"--resume", "-c", "--continue", "--model", "--thinking", "--worktree",
}

// thinkingRe: valid thinking level token (`off`, `low`, `medium`, `high`, `xhigh`, `max`).
var thinkingRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,19}$`)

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

// cleanPrompt: ensures the prompt is non-empty, NUL-free, and never starts
// with `-` (so argparse/clap never interprets it as an option).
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
		"--prompt": true, "-p": true, "--prompt-file": true, "--output": true,
		"--output-dir": true, "--workdir": true, "--resume": true,
		"--model": true, "--thinking": true, "--worktree": true,
	}
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if slices.Contains(placedOptions, name) {
			if takesValue[name] && !equal && n+1 < len(args) && !strings.HasPrefix(args[n+1], "-") {
				n++
			}
			continue
		}
		out = append(out, a)
	}
	return out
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

// turnArgs: builds CLI arguments for a Vibe headless turn.
func turnArgs(t Turn) []string {
	a := []string{
		"--prompt", cleanPrompt(t.Invite),
		"--output", "streaming",
		"--auto-approve",
		"--trust",
		"--workdir", t.Folder,
	}
	if t.Resumption != "" {
		a = append(a, "--resume", t.Resumption)
	} else {
		if t.Model != "" && t.SupportsModelFlag {
			a = append(a, "--model", t.Model)
		}
		if t.Thinking != "" && t.SupportsThinkingFlag {
			a = append(a, "--thinking", t.Thinking)
		}
	}
	if t.OutputDir != "" && t.SupportsOutputDir {
		a = append(a, "--output-dir", t.OutputDir)
	}
	extra := argsWithoutPlaced(t.Args)
	if t.MaxPrice != "" && !hasArg(extra, "--max-price") {
		a = append(a, "--max-price", t.MaxPrice)
	}
	return append(a, extra...)
}

// VibeCommand (pure): validates and constructs the CLI argv for a turn.
func VibeCommand(goos, bin string, t Turn) ([]string, error) {
	if t.Model != "" {
		if err := ModelAllowed(t.Model); err != nil {
			return nil, err
		}
	}
	if t.Thinking != "" && !thinkingRe.MatchString(t.Thinking) {
		return nil, fmt.Errorf("unreadable thinking level %q for vibe", t.Thinking)
	}
	if t.Resumption != "" && !SessionRe.MatchString(t.Resumption) {
		return nil, fmt.Errorf("unreadable vibe session %q", t.Resumption)
	}
	if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
		return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
			n, promptUnit(goos), max, goos)
	}
	return append([]string{bin}, turnArgs(t)...), nil
}

// turnUsage: tokens summed over the calls of one turn.
type turnUsage struct {
	Input, Output, CacheRead, Requests int64
}

// Result: combined result of a Vibe turn (stdout stream + export.json + meta.json).
type Result struct {
	Session    string
	Model      string
	Text       string
	Steps      int
	Usage      turnUsage
	Context    int64
	Cost       float64
	Outcome    string
	StopReason string
	ErrMessage string
	ErrCode    string
	ErrStatus  int
	MessageIDs []string
}

type streamMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	MessageID string `json:"message_id"`
}

// ParseOutput (pure): parses `--output streaming` (NDJSON of LLMMessage) or
// `--output json` (JSON array of LLMMessage). Non-JSON lines are ignored.
func ParseOutput(output string) Result {
	var r Result
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return r
	}
	var msgs []streamMessage
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &msgs); err != nil {
			msgs = nil
		}
	}
	if len(msgs) == 0 {
		for _, l := range strings.Split(output, "\n") {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, "{") {
				continue
			}
			var m streamMessage
			if json.Unmarshal([]byte(l), &m) != nil || m.Role == "" {
				continue
			}
			msgs = append(msgs, m)
		}
	}
	seenID := map[string]bool{}
	var lastText string
	for _, m := range msgs {
		if m.MessageID != "" && !seenID[m.MessageID] {
			seenID[m.MessageID] = true
			r.MessageIDs = append(r.MessageIDs, m.MessageID)
		}
		if m.Role == "assistant" {
			r.Steps++
			if s := strings.TrimSpace(m.Content); s != "" {
				lastText = s
			}
		}
	}
	r.Text = lastText
	return r
}

// ParseExportJSON (pure): parses Vibe 3.x `export.json` written into `--output-dir`.
func ParseExportJSON(raw []byte) Result {
	var doc struct {
		Outcome    string          `json:"outcome"`
		ExitCode   int             `json:"exit_code"`
		StopReason json.RawMessage `json:"stop_reason"`
		SessionID  string          `json:"session_id"`
		Steps      *int            `json:"steps"`
		CostUSD    float64         `json:"cost_usd"`
		Error      *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Usage *struct {
			InputTokens       int64 `json:"input_tokens"`
			OutputTokens      int64 `json:"output_tokens"`
			CachedInputTokens int64 `json:"cached_input_tokens"`
			TotalTokens       int64 `json:"total_tokens"`
		} `json:"usage"`
		Stats *struct {
			Steps                    int     `json:"steps"`
			SessionPromptTokens      int64   `json:"session_prompt_tokens"`
			SessionCompletionTokens  int64   `json:"session_completion_tokens"`
			ContextTokens            int64   `json:"context_tokens"`
			LastTurnPromptTokens     int64   `json:"last_turn_prompt_tokens"`
			LastTurnCompletionTokens int64   `json:"last_turn_completion_tokens"`
			SessionCost              float64 `json:"session_cost"`
		} `json:"stats"`
		Config *struct {
			ActiveModel string `json:"active_model"`
		} `json:"config"`
	}
	var r Result
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &doc) != nil {
		return r
	}
	if SessionRe.MatchString(strings.TrimSpace(doc.SessionID)) {
		r.Session = strings.TrimSpace(doc.SessionID)
	}
	r.Outcome = strings.TrimSpace(doc.Outcome)
	if len(doc.StopReason) > 0 && string(doc.StopReason) != "null" {
		var s string
		if json.Unmarshal(doc.StopReason, &s) == nil {
			r.StopReason = strings.TrimSpace(s)
		} else {
			r.StopReason = strings.TrimSpace(string(doc.StopReason))
		}
	}
	if doc.Error != nil {
		r.ErrMessage = strings.TrimSpace(doc.Error.Message)
		r.ErrCode = strings.TrimSpace(doc.Error.Code)
	}
	if doc.Steps != nil && *doc.Steps > 0 {
		r.Steps = *doc.Steps
	}
	if doc.CostUSD > 0 {
		r.Cost = doc.CostUSD
	}
	if doc.Config != nil {
		r.Model = strings.TrimSpace(doc.Config.ActiveModel)
	}
	if u := doc.Usage; u != nil {
		r.Usage.Input = u.InputTokens
		r.Usage.Output = u.OutputTokens
		r.Usage.CacheRead = u.CachedInputTokens
		if r.Steps > 0 {
			r.Usage.Requests = int64(r.Steps)
		} else if u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0 {
			r.Usage.Requests = 1
		}
		if r.Steps == 1 {
			tot := u.TotalTokens
			if tot <= 0 {
				tot = u.InputTokens + u.OutputTokens
			}
			if tot > 0 {
				r.Context = tot
			}
		}
	}
	if s := doc.Stats; s != nil {
		if r.Steps == 0 && s.Steps > 0 {
			r.Steps = s.Steps
		}
		if r.Usage.Input == 0 && s.SessionPromptTokens > 0 {
			r.Usage.Input = s.SessionPromptTokens
		}
		if r.Usage.Output == 0 && s.SessionCompletionTokens > 0 {
			r.Usage.Output = s.SessionCompletionTokens
		}
		if r.Usage.Requests == 0 && s.Steps > 0 {
			r.Usage.Requests = int64(s.Steps)
		}
		if r.Cost == 0 && s.SessionCost > 0 {
			r.Cost = s.SessionCost
		}
		if s.ContextTokens > 0 {
			r.Context = s.ContextTokens
		} else if s.LastTurnPromptTokens+s.LastTurnCompletionTokens > 0 {
			r.Context = s.LastTurnPromptTokens + s.LastTurnCompletionTokens
		}
	}
	// Vibe counts the tokens read from the cache in its input: Input keeps the fresh ones only.
	r.Usage.Input = max(r.Usage.Input-r.Usage.CacheRead, 0)
	return r
}

// ParseSessionMeta (pure): parses Vibe's `meta.json` (in `<output-dir>/session/meta.json`
// or `$VIBE_HOME/logs/session/<dir>/meta.json`).
func ParseSessionMeta(raw []byte) Result {
	var doc struct {
		SessionID string `json:"session_id"`
		Config    *struct {
			ActiveModel string `json:"active_model"`
		} `json:"config"`
		Stats *struct {
			Steps                    int     `json:"steps"`
			SessionPromptTokens      int64   `json:"session_prompt_tokens"`
			SessionCompletionTokens  int64   `json:"session_completion_tokens"`
			ContextTokens            int64   `json:"context_tokens"`
			LastTurnPromptTokens     int64   `json:"last_turn_prompt_tokens"`
			LastTurnCompletionTokens int64   `json:"last_turn_completion_tokens"`
			SessionCost              float64 `json:"session_cost"`
		} `json:"stats"`
	}
	var r Result
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &doc) != nil {
		return r
	}
	if SessionRe.MatchString(strings.TrimSpace(doc.SessionID)) {
		r.Session = strings.TrimSpace(doc.SessionID)
	}
	if doc.Config != nil {
		r.Model = strings.TrimSpace(doc.Config.ActiveModel)
	}
	if s := doc.Stats; s != nil {
		r.Steps = s.Steps
		r.Usage.Input = s.SessionPromptTokens
		r.Usage.Output = s.SessionCompletionTokens
		if s.Steps > 0 {
			r.Usage.Requests = int64(s.Steps)
		}
		r.Cost = s.SessionCost
		if s.ContextTokens > 0 {
			r.Context = s.ContextTokens
		} else if s.LastTurnPromptTokens+s.LastTurnCompletionTokens > 0 {
			r.Context = s.LastTurnPromptTokens + s.LastTurnCompletionTokens
		} else if s.Steps == 1 && s.SessionPromptTokens+s.SessionCompletionTokens > 0 {
			r.Context = s.SessionPromptTokens + s.SessionCompletionTokens
		}
	}
	return r
}

// MergeResults (pure): combines stdout messages, 3.x `export.json`, session
// `meta.json`, stderr, and process exit error into one turn Result.
func MergeResults(streamRes, exportRes, metaRes Result, errs string, exitErr error) Result {
	r := streamRes
	// Session ID: export.json > meta.json > stream.
	if exportRes.Session != "" {
		r.Session = exportRes.Session
	} else if metaRes.Session != "" {
		r.Session = metaRes.Session
	}
	// Model: export.json > meta.json.
	if exportRes.Model != "" {
		r.Model = exportRes.Model
	} else if metaRes.Model != "" {
		r.Model = metaRes.Model
	}
	// Steps: export.json > meta.json > stream.
	if exportRes.Steps > 0 {
		r.Steps = exportRes.Steps
	} else if metaRes.Steps > 0 {
		r.Steps = metaRes.Steps
	}
	// Usage: export.json (single-run exact, includes cache read) > meta.json.
	if exportRes.Usage.Input > 0 || exportRes.Usage.Output > 0 || exportRes.Usage.CacheRead > 0 {
		r.Usage = exportRes.Usage
		if r.Usage.Requests == 0 && r.Steps > 0 {
			r.Usage.Requests = int64(r.Steps)
		}
	} else if metaRes.Usage.Input > 0 || metaRes.Usage.Output > 0 {
		r.Usage = metaRes.Usage
	}
	// Context fill level: meta.json's `stats.context_tokens` is exact even on
	// multi-step turns; fall back to export.json.
	if metaRes.Context > 0 {
		r.Context = metaRes.Context
	} else if exportRes.Context > 0 {
		r.Context = exportRes.Context
	}
	if exportRes.Cost > 0 {
		r.Cost = exportRes.Cost
	} else if metaRes.Cost > 0 {
		r.Cost = metaRes.Cost
	}
	r.Outcome = exportRes.Outcome
	r.StopReason = exportRes.StopReason
	r.ErrMessage = exportRes.ErrMessage
	r.ErrCode = exportRes.ErrCode

	// Error detection when export.json reported a non-finished outcome or was absent.
	if r.Outcome != "" && r.Outcome != "finished" && r.ErrMessage == "" {
		if f := endErrors(errs); f != "" {
			r.ErrMessage = f
		} else {
			r.ErrMessage = r.Outcome
		}
	} else if r.Outcome == "" && exitErr != nil && exitErr != errProcessExited {
		if r.ErrMessage == "" {
			if f := endErrors(errs); f != "" {
				r.ErrMessage = f
			} else {
				r.ErrMessage = exitCode(exitErr)
			}
		}
	}
	if r.ErrStatus == 0 && (strings.Contains(r.ErrMessage, "429") || strings.Contains(errs, "429")) {
		r.ErrStatus = 429
	}
	return r
}

// Err: non-nil when the turn did not complete cleanly.
func (r Result) Err() error {
	if r.Outcome == "finished" {
		return nil
	}
	if r.Outcome != "" && r.Outcome != "finished" {
		if r.ErrMessage != "" {
			return fmt.Errorf("vibe (%s) : %s", r.Outcome, summary(r.ErrMessage, r.Outcome))
		}
		return fmt.Errorf("vibe: stopped %s", r.Outcome)
	}
	if r.ErrMessage != "" {
		return fmt.Errorf("vibe: %s", summary(r.ErrMessage, "error"))
	}
	if r.Steps == 0 && r.Text == "" {
		return errors.New("vibe: no assistant reply in JSON output")
	}
	return nil
}

// isLocalLimit: a turn stopped by Vibe's own CLI caps (`--max-price`,
// `--max-turns`, `--max-tokens`, `--time-limit`), NOT provider quota exhaustion.
func (r Result) isLocalLimit() bool {
	switch r.Outcome {
	case "price_limit", "turn_limit", "token_limit", "deadline", "terminated":
		return true
	}
	return false
}

// RateLimited: the turn failed on a Mistral HTTP 429 or quota/credit refusal.
func (r Result) RateLimited() bool {
	if r.isLocalLimit() {
		return false
	}
	if r.ErrStatus == 429 || r.ErrCode == "429" || r.ErrCode == "1300" || r.ErrCode == "rate_limit" {
		return true
	}
	return r.ErrMessage != "" && OutOfCreditSign(r.ErrMessage)
}

// QuotaWindow (pure): maps a rate-limited / exhausted turn to the Odea
// `(window, resumeAt, report)` reported via `OnPlanExhausted`.
func (r Result) QuotaWindow(now time.Time) (window string, resumed time.Time, report bool) {
	if !r.RateLimited() {
		return "", time.Time{}, false
	}
	s := strings.ToLower(r.ErrMessage + " " + r.ErrCode)
	switch {
	case strings.Contains(s, "month") || strings.Contains(s, "budget") || strings.Contains(s, "credit") ||
		strings.Contains(s, "billing") || strings.Contains(s, "balance") || strings.Contains(s, "insufficient"):
		return "cycle", NextUTCMidnight(now), true
	case strings.Contains(s, "per-day") || strings.Contains(s, "per day") || strings.Contains(s, "daily"):
		return "jour", NextUTCMidnight(now), true
	default:
		// Transient Mistral RPS/TPM 429: mark saturated briefly so Odea
		// steers new work elsewhere and recovers automatically.
		return "5h", now.Add(5 * time.Minute), true
	}
}

// OutOfCreditSign (pure): whether an error message signals HTTP 429, rate
// limiting, or exhausted provider credit/quota.
func OutOfCreditSign(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{
		"rate-limited", "rate limit", "rate limits exceeded", "ratelimit",
		"quota exceeded", "insufficient_quota", "insufficient quota",
		"too many requests", "http 429", "status 429", "code 429",
		"status: 429", "error 429", "capacity exceeded", "credit balance",
		"monthly limit", "code 1300",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// FindSessionInDir (pure filesystem scan): locates the Vibe session directory
// under `sessionsDir` (`$VIBE_HOME/logs/session`) created or updated by a turn
// in `folder` at or after `since`. Prefers an exact `message_id` match in
// `messages.jsonl` (collision-free across concurrent sessions in the same
// repository), falling back to the newest unclaimed matching session directory.
func FindSessionInDir(sessionsDir, folder string, since time.Time, messageIDs []string, claimed map[string]bool) Result {
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		return Result{}
	}
	cleanFolder := filepath.Clean(folder)
	cutoff := since.Add(-2 * time.Second)

	type candidate struct {
		dir   string
		mtime time.Time
		meta  Result
	}
	var cands []candidate
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(sessionsDir, e.Name())
		metaPath := filepath.Join(dir, "meta.json")
		st, err := os.Stat(metaPath)
		if err != nil {
			continue
		}
		if !since.IsZero() && st.ModTime().Before(cutoff) {
			continue
		}
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		if cleanFolder != "" && !metaMatchesFolder(raw, cleanFolder) {
			continue
		}
		m := ParseSessionMeta(raw)
		if m.Session == "" {
			continue
		}
		cands = append(cands, candidate{dir: dir, mtime: st.ModTime(), meta: m})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mtime.After(cands[j].mtime) })

	if len(messageIDs) > 0 {
		for _, c := range cands {
			if messagesFileContainsAny(filepath.Join(c.dir, "messages.jsonl"), messageIDs) {
				return c.meta
			}
		}
	}
	for _, c := range cands {
		if !claimed[c.meta.Session] {
			return c.meta
		}
	}
	return Result{}
}

func metaMatchesFolder(raw []byte, cleanFolder string) bool {
	var doc struct {
		Environment struct {
			WorkingDirectory string `json:"working_directory"`
		} `json:"environment"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Environment.WorkingDirectory == "" {
		return false
	}
	return filepath.Clean(doc.Environment.WorkingDirectory) == cleanFolder
}

func messagesFileContainsAny(path string, ids []string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	content := string(b)
	for _, id := range ids {
		if id != "" && strings.Contains(content, id) {
			return true
		}
	}
	return false
}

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

var reAnsi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)?`)

const frame = "│┃║|╭╮╰╯┌┐└┘╔╗╚╝─━═ \t"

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

func withErrors(err error, errs string) error {
	if f := endErrors(errs); f != "" {
		return fmt.Errorf("%v; stderr: %s", err, f)
	}
	return err
}

// currentTurn: a started turn (replaceable by tests).
type currentTurn interface {
	Finished() <-chan struct{}
	Result() (string, error)
	Errors() string
	Active() bool
	Stop() error
}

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

var outputsWait = 5 * time.Second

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

func (t *turnProcess) Fingerprint() (int, string, string) {
	pid := 0
	if t.cmd != nil && t.cmd.Process != nil {
		pid = t.cmd.Process.Pid
	}
	return pid, t.outputPath, t.errorsPath
}

func (t *turnProcess) Active() bool {
	select {
	case <-t.done:
		return false
	default:
	}
	return activeTree(t.cmd)
}

func (t *turnProcess) Stop() error {
	select {
	case <-t.done:
		return nil
	default:
	}
	return stopTree(t.cmd, t.done)
}
