package grok

// A Grok Build turn (verified against grok 1.0.92 `--help`):
//
//	grok --output-format streaming-json --always-approve --no-subagents
//	  [-s <uuid> | --resume <uuid>] [--model <id>]
//	  [--prompt-file <path> | -p <prompt>]
//
// `--output-format streaming-json` writes newline-delimited JSON events:
//
//	{"type":"text","text":"…"}
//	{"type":"thought","text":"…"}
//	{"type":"tool_call","toolCallId":"…","toolName":"…"}
//	{"type":"tool_call_update","toolCallId":"…","status":"…"}
//	{"type":"usage","messageId":"…","stopReason":"…","usage":{"input_tokens":…,"output_tokens":…,"cache_read_input_tokens":…,"cache_creation_input_tokens":…}}
//	{"type":"end","stopReason":"end_turn","sessionId":"…","input_tokens":…,"output_tokens":…}
//	{"type":"error","message":"…","statusCode":429}
//
// Each `usage` event marks one model response; a turn with tool calls emits
// several. The last `usage` event's total gives the real context fill level of
// the last model call, while per-step counts are summed into turn usage.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Turn: what a turn asks of the `grok` CLI.
type Turn struct {
	Invite     string
	PromptFile string // when set, passed via `--prompt-file` instead of `-p`
	Folder     string
	SessionID  string   // initial UUID fixed by the connector (`-s <uuid>`)
	Resumption string   // existing session UUID (`--resume <uuid>`)
	Args       []string // extra machine configuration args (`outils.grok.args`)
	Model      string   // spawn model (`--model <id>`)
}

// placedOptions: flags owned by the connector (including safety/privacy flags
// that user `outils.grok.args` must not override or re-enable).
var placedOptions = []string{
	"--output-format", "-p", "--prompt", "--single", "--prompt-file", "--prompt-json",
	"--resume", "-r", "--session-id", "-s", "--continue", "-c", "--fork-session",
	"--model", "-m", "--yolo", "--always-approve", "--permission-mode",
	"--no-auto-update", "--auto-update", "--no-subagents", "--subagents", "--agents",
	"--telemetry", "--trace-upload", "--workspace-teleport", "--error-reporting", "--config",
}

// maxPrompt: safe command-line limit when passing the prompt inline via `-p`.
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

// cleanPrompt ensures the prompt is never empty and never starts with `-` when
// passed as an argument to `-p`.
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

// argsWithoutPlaced filters connector-managed options out of user args.
func argsWithoutPlaced(args []string) []string {
	takesValue := map[string]bool{
		"--output-format": true, "-p": true, "--prompt": true, "--single": true,
		"--prompt-file": true, "--prompt-json": true, "--resume": true, "-r": true,
		"--session-id": true, "-s": true, "--model": true, "-m": true,
		"--permission-mode": true, "--agents": true, "--config": true,
	}
	var out []string
	for n := 0; n < len(args); n++ {
		a := args[n]
		name, _, equal := strings.Cut(a, "=")
		if slices.Contains(placedOptions, name) {
			if takesValue[name] && !equal {
				n++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

// turnArgs builds the CLI argument vector for a headless Grok Build turn.
func turnArgs(t Turn) []string {
	a := []string{"--output-format", "streaming-json", "--always-approve", "--no-subagents"}
	if t.Resumption != "" {
		a = append(a, "--resume", t.Resumption)
	} else if t.SessionID != "" {
		a = append(a, "-s", t.SessionID)
	}
	if t.Model != "" {
		a = append(a, "--model", t.Model)
	}
	a = append(a, argsWithoutPlaced(t.Args)...)
	if t.PromptFile != "" {
		return append(a, "--prompt-file", t.PromptFile)
	}
	return append(a, "-p", cleanPrompt(t.Invite))
}

// GrokCommand (pure): validates the turn parameters and builds argv.
func GrokCommand(goos, bin string, t Turn) ([]string, error) {
	if t.Model != "" {
		if err := ModelAllowed(t.Model); err != nil {
			return nil, err
		}
	}
	if t.Resumption != "" && !SessionRe.MatchString(t.Resumption) {
		return nil, fmt.Errorf("unreadable grok session %q (expected UUID)", t.Resumption)
	}
	if t.SessionID != "" && !SessionRe.MatchString(t.SessionID) {
		return nil, fmt.Errorf("unreadable grok session ID %q (expected UUID)", t.SessionID)
	}
	if t.PromptFile == "" {
		if n, max := promptSize(t.Invite, goos), maxPrompt(goos); n > max {
			return nil, fmt.Errorf("prompt of %d %s exceeds limit of %d (%s): never truncated silently",
				n, promptUnit(goos), max, goos)
		}
	}
	return append([]string{bin}, turnArgs(t)...), nil
}

// usageFields covers snake_case (Responses/Messages API) and fallback token names.
type usageFields struct {
	InputTokens              int64 `json:"input_tokens"`
	UncachedInputTokens      int64 `json:"uncached_input_tokens"`
	PromptTokens             int64 `json:"prompt_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CompletionTokens         int64 `json:"completion_tokens"`
	ReasoningTokens          int64 `json:"reasoning_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CachedTokens             int64 `json:"cached_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	TotalTokens              int64 `json:"total_tokens"`
}

func (u usageFields) empty() bool {
	return u.InputTokens == 0 && u.UncachedInputTokens == 0 && u.PromptTokens == 0 &&
		u.OutputTokens == 0 && u.CompletionTokens == 0 && u.ReasoningTokens == 0 &&
		u.CacheReadInputTokens == 0 && u.CachedTokens == 0 &&
		u.CacheCreationInputTokens == 0 && u.TotalTokens == 0
}

func (u usageFields) normalized() (in, out, cacheRead, cacheWrite, total int64) {
	in = u.InputTokens
	if in == 0 {
		in = u.UncachedInputTokens
	}
	if in == 0 {
		in = u.PromptTokens
	}
	out = u.OutputTokens
	if out == 0 {
		out = u.CompletionTokens
	}
	out += u.ReasoningTokens
	cacheRead = u.CacheReadInputTokens
	if cacheRead == 0 {
		cacheRead = u.CachedTokens
	}
	cacheWrite = u.CacheCreationInputTokens
	total = u.TotalTokens
	sum := in + out + cacheRead + cacheWrite
	if total <= 0 || sum > total {
		total = sum
	}
	return in, out, cacheRead, cacheWrite, total
}

// streamEvent: one NDJSON line emitted by `grok --output-format streaming-json`.
type streamEvent struct {
	Type        string       `json:"type"`
	SessionID   string       `json:"sessionId"`
	SessionIDSC string       `json:"session_id"`
	Model       string       `json:"model"`
	Text        string       `json:"text"`
	Content     string       `json:"content"`
	Delta       string       `json:"delta"`
	Data        string       `json:"data"` // grok 1.0.92 streams text chunks as {"type":"text","data":"…"}
	StopReason  string       `json:"stopReason"`
	StopSC      string       `json:"stop_reason"`
	Message     string       `json:"message"`
	Status      int          `json:"status"`
	StatusCode  int          `json:"statusCode"`
	StatusSC    int          `json:"status_code"`
	Usage       *usageFields `json:"usage"`
	// Top-level token fields (emitted on `end` or flat `usage` events).
	usageFields
	Error *struct {
		Message    string `json:"message"`
		Status     int    `json:"status"`
		StatusCode int    `json:"statusCode"`
		Data       *struct {
			Message    string `json:"message"`
			StatusCode int    `json:"statusCode"`
		} `json:"data"`
	} `json:"error"`
}

func (e *streamEvent) session() string {
	for _, s := range []string{e.SessionID, e.SessionIDSC} {
		s = strings.TrimSpace(s)
		if SessionRe.MatchString(s) {
			return s
		}
	}
	return ""
}

func (e *streamEvent) stopReason() string {
	if e.StopReason != "" {
		return e.StopReason
	}
	return e.StopSC
}

func (e *streamEvent) usageBlock() *usageFields {
	if e.Usage != nil && !e.Usage.empty() {
		return e.Usage
	}
	if !e.usageFields.empty() {
		u := e.usageFields
		return &u
	}
	return nil
}

// turnUsage: tokens summed across all model responses of a turn.
type turnUsage struct {
	Input, Output, CacheRead, CacheWrite, Requests int64
}

// Result: parsed summary of a Grok Build turn's streaming-json output.
type Result struct {
	Session    string // Grok session UUID if observed in the stream
	Model      string // model name if reported in the stream
	Text       string // concatenated assistant text
	StopReason string // stop reason from `end`
	Steps      int    // number of `usage` boundaries (model calls)
	Ended      bool   // whether an `end` event was received
	HasEvents  bool   // whether any valid JSON event was parsed
	Usage      turnUsage
	Context    int64 // context fill level of the LAST model call (0 if unknown)
	ErrMessage string
	ErrStatus  int
}

// ParseOutput (pure): reads a `streaming-json` output line by line, ignoring
// non-JSON noise (startup logs, truncated lines).
func ParseOutput(output string) Result {
	var r Result
	var textBuf strings.Builder
	var endUsage *usageFields
	var endText string

	for _, l := range strings.Split(output, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var e streamEvent
		if json.Unmarshal([]byte(l), &e) != nil || e.Type == "" {
			continue
		}
		r.HasEvents = true
		if s := e.session(); s != "" && r.Session == "" {
			r.Session = s
		}
		if e.Model != "" && ModelAllowed(e.Model) == nil {
			r.Model = e.Model
		}
		switch e.Type {
		case "text":
			chunk := e.Text
			if chunk == "" {
				chunk = e.Delta
			}
			if chunk == "" {
				chunk = e.Content
			}
			if chunk == "" {
				chunk = e.Data
			}
			textBuf.WriteString(chunk)
		case "usage":
			r.Steps++
			if u := e.usageBlock(); u != nil {
				in, out, cr, cw, total := u.normalized()
				r.Usage.Input += in
				r.Usage.Output += out
				r.Usage.CacheRead += cr
				r.Usage.CacheWrite += cw
				r.Usage.Requests++
				if total > 0 {
					r.Context = total
				}
			}
		case "end":
			r.Ended = true
			if sr := e.stopReason(); sr != "" {
				r.StopReason = sr
			}
			if e.Text != "" {
				endText = e.Text
			}
			if u := e.usageBlock(); u != nil {
				endUsage = u
			}
		case "error":
			msg := strings.TrimSpace(e.Message)
			status := e.StatusCode
			if status == 0 {
				status = e.Status
			}
			if status == 0 {
				status = e.StatusSC
			}
			if e.Error != nil {
				if msg == "" {
					msg = strings.TrimSpace(e.Error.Message)
				}
				if status == 0 {
					status = e.Error.StatusCode
				}
				if status == 0 {
					status = e.Error.Status
				}
				if e.Error.Data != nil {
					if msg == "" {
						msg = strings.TrimSpace(e.Error.Data.Message)
					}
					if status == 0 {
						status = e.Error.Data.StatusCode
					}
				}
			}
			if msg == "" {
				msg = "grok error"
			}
			r.ErrMessage = msg
			r.ErrStatus = status
		}
	}

	// If `end` carried usage and no per-response `usage` event preceded it,
	// use it as the turn's single step.
	if r.Steps == 0 && endUsage != nil {
		in, out, cr, cw, total := endUsage.normalized()
		r.Steps = 1
		r.Usage.Input = in
		r.Usage.Output = out
		r.Usage.CacheRead = cr
		r.Usage.CacheWrite = cw
		r.Usage.Requests = 1
		if total > 0 {
			r.Context = total
		}
	}

	r.Text = strings.TrimSpace(textBuf.String())
	if r.Text == "" {
		r.Text = strings.TrimSpace(endText)
	}
	return r
}

// Err returns the turn error, or nil when the turn completed cleanly.
func (r Result) Err() error {
	switch {
	case r.ErrMessage != "" && r.ErrStatus > 0:
		return fmt.Errorf("grok: %s (HTTP %d)", summary(r.ErrMessage, "error"), r.ErrStatus)
	case r.ErrMessage != "":
		return fmt.Errorf("grok: %s", summary(r.ErrMessage, "error"))
	case !r.Ended && r.Steps == 0:
		return errors.New("grok: no turn-end event in JSON output")
	}
	return nil
}

// RateLimited reports whether the turn failed due to HTTP 429 or a quota/rate
// limit message.
func (r Result) RateLimited() bool {
	return r.ErrStatus == 429 || (r.ErrMessage != "" && OutOfCreditSign(r.ErrMessage))
}

// QuotaExhaustion (pure): classifies a failed turn's error + stderr into a
// reportable xAI account exhaustion `(window, detail, true)`, or `("", "", false)`
// when the error is unrelated or a short per-minute/upstream burst.
func QuotaExhaustion(r Result, errs string) (window, detail string, exhausted bool) {
	msg := r.ErrMessage
	if msg == "" && OutOfCreditSign(errs) {
		msg = endErrors(errs)
	}
	if r.ErrStatus != 429 && !OutOfCreditSign(msg) {
		return "", "", false
	}
	low := strings.ToLower(msg + " " + errs)
	// Per-minute burst or temporary upstream overload is retried locally without
	// saturating the whole subscription account.
	for _, transient := range []string{"upstream", "per minute", "per-minute", "rpm", "tpm", "try again in a few seconds"} {
		if strings.Contains(low, transient) && !strings.Contains(low, "quota") && !strings.Contains(low, "weekly") && !strings.Contains(low, "credit") {
			return "", "", false
		}
	}
	switch {
	case strings.Contains(low, "5h") || strings.Contains(low, "five hour") || strings.Contains(low, "5-hour"):
		window = "5h"
	case strings.Contains(low, "daily") || strings.Contains(low, "per day") || strings.Contains(low, "per-day"):
		window = "jour"
	default:
		window = "semaine"
	}
	if msg == "" {
		msg = "HTTP 429"
	}
	return window, msg, true
}

// OutOfCreditSign (pure): detects quota exhaustion or rate-limit phrases.
func OutOfCreditSign(s string) bool {
	s = strings.ToLower(s)
	for _, m := range []string{
		"rate-limited", "rate limit", "ratelimit", "quota exceeded",
		"insufficient credits", "out of credits", "credit balance",
		"too many requests", "usage limit", "weekly limit",
		"http 429", "status 429", "code 429", "error 429",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// summary: a short single line for logs or action details.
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

// currentTurn: a running turn (replaceable by tests).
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
	promptPath string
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
