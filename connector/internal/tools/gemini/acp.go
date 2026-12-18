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
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// acpConfig: what is needed to start or re-adopt an `agy acp` server.
type acpConfig struct {
	Key     string
	Binary  string
	Args    []string
	Folder  string
	Env     []string
	OnUsage func(used int64)
}

// acpPromptUsage: the `usage` returned by `session/prompt` (already a per-turn
// delta, measured on agy 1.5.14: unlike `agy -p`, the counters are not cumulated
// from one ACP prompt to the next).
type acpPromptUsage struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	ThoughtTokens     int64 `json:"thoughtTokens"`
	CachedReadTokens  int64 `json:"cachedReadTokens"`
	CachedWriteTokens int64 `json:"cachedWriteTokens"`
}

// acpPromptResponse: the end of a `session/prompt` (or of a re-adopted prompt).
type acpPromptResponse struct {
	StopReason string
	Text       string
	Usage      *acpPromptUsage
	Err        error
}

// acpEngine: the interface of a held `agy acp` server (replaceable in tests).
type acpEngine interface {
	Call(ctx context.Context, method string, params map[string]any) (map[string]any, error)
	Prompt(id int64, sessionID, text string, onInput func()) (<-chan acpPromptResponse, error)
	WatchAdoptedPrompt(id int64, onInput func()) <-chan acpPromptResponse
	LastContext() (int64, string)
	LastError() string
	Alive() bool
	Detached() bool
	Close()
}

// persistedACPRelay: the identity of a detached relay of `agy acp`, persisted on
// the conversation for re-adoption after a restart of the connector.
type persistedACPRelay struct {
	SystemdUnit      string   `json:"unit,omitempty"`
	Socket           string   `json:"socket"`
	Errors           string   `json:"errors,omitempty"`
	PID              int      `json:"pid"`
	Start            string   `json:"start"`
	EnginePID        int      `json:"engine_pid"`
	EngineStart      string   `json:"engine_start"`
	ACPSession       string   `json:"acp_session,omitempty"`
	PlacedModel      string   `json:"placed_model,omitempty"`
	InFlightTurn     bool     `json:"turn_in_flight,omitempty"`
	First            bool     `json:"first,omitempty"`
	PromptID         int64    `json:"prompt_id,omitempty"`
	StepBefore       *int     `json:"step_before,omitempty"`
	InFlightMessages []string `json:"messages_in_flight,omitempty"`
}

// acpRelayBanner: the first JSON line written by `zcode.RelayMain`
// (`agora __relais-gemini`) on connection to its Unix socket.
type acpRelayBanner struct {
	Relay  int    `json:"relais"`
	PID    int    `json:"pid"`
	Start  string `json:"debut"`
	Engine struct {
		PID   int    `json:"pid"`
		Start string `json:"debut"`
	} `json:"moteur"`
}

type acpPromptWait struct {
	ch        chan acpPromptResponse
	onInput   func()
	seenEntry bool
	text      strings.Builder
}

// acpClient: the real implementation of acpEngine over a reader/writer pair
// (direct pipes of a child process, or the Unix socket of a detached relay).
type acpClient struct {
	stdin   io.WriteCloser
	muW     sync.Mutex
	mu      sync.Mutex
	seq     atomic.Int64
	calls   map[int64]chan acpRPCResponse
	prompts map[int64]*acpPromptWait

	ctxUsed int64
	ctxAt   string

	onUsage   func(int64)
	errMu     sync.Mutex
	errBounds []byte
	errFile   string

	detached  bool
	enginePID int
	shut      func()
	done      chan struct{}
	closed    bool
}

type acpRPCResponse struct {
	res map[string]any
	err error
}

type acpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *acpRPCError) Error() string {
	return fmt.Sprintf("acp (%d) : %s", e.Code, e.Message)
}

// newACPClientFromStream: builds a acpClient over any stream (used in
// production on pipes/socket, and in unit tests on io.Pipe). If `startReading`
// is false, the caller can register a re-adopted prompt (`WatchAdoptedPrompt`)
// before calling `launchReading(lecteur)` so as to miss nothing of the buffer the
// relay replays.
func newACPClientFromStream(reader *bufio.Reader, stdin io.WriteCloser, cfg acpConfig, detached bool,
	errFile string, shut func(), startReading bool) *acpClient {
	c := &acpClient{
		stdin:    stdin,
		calls:    map[int64]chan acpRPCResponse{},
		prompts:  map[int64]*acpPromptWait{},
		onUsage:  cfg.OnUsage,
		errFile:  errFile,
		detached: detached,
		shut:     shut,
		done:     make(chan struct{}),
	}
	c.seq.Store(100)
	if startReading {
		c.launchReading(reader, nil)
	}
	return c
}

func (c *acpClient) launchReading(reader *bufio.Reader, afterRead func()) {
	go func() {
		c.readLoop(reader)
		if afterRead != nil {
			afterRead()
		}
		close(c.done)
		c.closeAllPending(errors.New("acp connection closed"))
	}()
}

func (c *acpClient) nextID() int64 {
	id := nextPromptID()
	advanceSeq(&c.seq, id)
	return id
}

func (c *acpClient) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.muW.Lock()
	defer c.muW.Unlock()
	_, err = c.stdin.Write(b)
	return err
}

func (c *acpClient) Call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	if !c.Alive() {
		return nil, errors.New("acp server stopped")
	}
	id := c.nextID()
	ch := make(chan acpRPCResponse, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("acp server closed")
	}
	c.calls[id] = ch
	c.mu.Unlock()

	if params == nil {
		params = map[string]any{}
	}
	if err := c.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case r := <-ch:
		return r.res, r.err
	case <-c.done:
		return nil, c.enrichError(errors.New("acp server exited during " + method))
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%s : %w", method, ctx.Err())
	}
}

func (c *acpClient) Prompt(id int64, sessionID, text string, onInput func()) (<-chan acpPromptResponse, error) {
	if !c.Alive() {
		return nil, errors.New("acp server stopped")
	}
	if id <= 0 {
		id = c.nextID()
	} else {
		advancePromptID(id)
		advanceSeq(&c.seq, id)
	}
	ch := make(chan acpPromptResponse, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("acp server closed")
	}
	c.prompts[id] = &acpPromptWait{ch: ch, onInput: onInput}
	c.mu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "session/prompt",
		"params": map[string]any{
			"sessionId": sessionID,
			"prompt":    []any{map[string]any{"type": "text", "text": text}},
		},
	}
	if err := c.writeJSON(req); err != nil {
		c.mu.Lock()
		delete(c.prompts, id)
		c.mu.Unlock()
		return nil, err
	}
	return ch, nil
}

func (c *acpClient) WatchAdoptedPrompt(id int64, onInput func()) <-chan acpPromptResponse {
	advancePromptID(id)
	advanceSeq(&c.seq, id)
	ch := make(chan acpPromptResponse, 1)
	c.mu.Lock()
	c.prompts[id] = &acpPromptWait{ch: ch, onInput: onInput}
	c.mu.Unlock()
	return ch
}

func (c *acpClient) readLoop(r *bufio.Reader) {
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			c.handleLine(line)
		}
		if err != nil {
			return
		}
	}
}

func (c *acpClient) handleLine(raw []byte) {
	s := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(s, "{") {
		return
	}
	var msg struct {
		ID     *json.RawMessage `json:"id"`
		Method string           `json:"method"`
		Params json.RawMessage  `json:"params"`
		Result json.RawMessage  `json:"result"`
		Error  *acpRPCError     `json:"error"`
	}
	if json.Unmarshal([]byte(s), &msg) != nil {
		return
	}
	// Server-to-client callback (method != "" and id != nil): answer -32601 cleanly
	// so as never to block the ACP server.
	if msg.Method != "" && msg.ID != nil {
		_ = c.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      msg.ID,
			"error":   map[string]any{"code": -32601, "message": "Method not found"},
		})
		return
	}
	// `session/update` notification.
	if msg.Method == "session/update" {
		c.handleUpdate(msg.Params)
		return
	}
	if msg.ID == nil {
		return
	}
	var id int64
	if json.Unmarshal(*msg.ID, &id) != nil {
		return
	}
	c.mu.Lock()
	callCh := c.calls[id]
	if callCh != nil {
		delete(c.calls, id)
	}
	promptWaiting := c.prompts[id]
	if promptWaiting != nil {
		delete(c.prompts, id)
	}
	c.mu.Unlock()

	if callCh != nil {
		if msg.Error != nil {
			callCh <- acpRPCResponse{err: msg.Error}
			return
		}
		var res map[string]any
		if len(msg.Result) > 0 && string(msg.Result) != "null" {
			_ = json.Unmarshal(msg.Result, &res)
		}
		if res == nil {
			res = map[string]any{}
		}
		callCh <- acpRPCResponse{res: res}
		return
	}
	if promptWaiting != nil {
		if msg.Error != nil {
			promptWaiting.ch <- acpPromptResponse{Err: msg.Error}
			return
		}
		if promptWaiting.onInput != nil && !promptWaiting.seenEntry {
			promptWaiting.seenEntry = true
			promptWaiting.onInput()
		}
		var rp struct {
			StopReason string          `json:"stopReason"`
			Usage      *acpPromptUsage `json:"usage"`
		}
		_ = json.Unmarshal(msg.Result, &rp)
		promptWaiting.ch <- acpPromptResponse{
			StopReason: rp.StopReason,
			Text:       strings.TrimSpace(promptWaiting.text.String()),
			Usage:      rp.Usage,
		}
	}
}

func (c *acpClient) handleUpdate(raw json.RawMessage) {
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Used          *int64 `json:"used"`
			Content       *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	su := p.Update.SessionUpdate
	if su == "usage_update" && p.Update.Used != nil && *p.Update.Used > 0 {
		used := *p.Update.Used
		at := nowISO()
		c.mu.Lock()
		c.ctxUsed, c.ctxAt = used, at
		c.mu.Unlock()
		if c.onUsage != nil {
			c.onUsage(used)
		}
	}
	// At the first sign that an in-flight prompt is running, confirm the entry of the
	// messages and accumulate the start of the reply text for the log. If a new
	// session/prompt has just made the previous turn yield (ACP steering), only the
	// current prompt (highest id) receives the following chunks.
	if su == "usage_update" || su == "agent_message_chunk" || su == "agent_thought_chunk" || su == "user_message_chunk" || su == "tool_call" {
		var callback func()
		c.mu.Lock()
		var maxID int64
		var att *acpPromptWait
		for id, cand := range c.prompts {
			if att == nil || id > maxID {
				maxID, att = id, cand
			}
		}
		if att != nil {
			if su == "agent_message_chunk" && p.Update.Content != nil && p.Update.Content.Text != "" &&
				att.text.Len() < acpSummaryText {
				rest := acpSummaryText - att.text.Len()
				txt := p.Update.Content.Text
				if len(txt) > rest {
					txt = txt[:rest]
				}
				att.text.WriteString(txt)
			}
			if att.onInput != nil && !att.seenEntry &&
				((su == "usage_update" && p.Update.Used != nil && *p.Update.Used > 0) ||
					su == "agent_message_chunk" || su == "agent_thought_chunk" || su == "user_message_chunk" || su == "tool_call") {
				att.seenEntry = true
				callback = att.onInput
			}
		}
		c.mu.Unlock()
		if callback != nil {
			callback()
		}
	}
}

func (c *acpClient) closeAllPending(baseErr error) {
	err := c.enrichError(baseErr)
	c.mu.Lock()
	calls := c.calls
	prompts := c.prompts
	c.calls = map[int64]chan acpRPCResponse{}
	c.prompts = map[int64]*acpPromptWait{}
	c.mu.Unlock()
	for _, ch := range calls {
		ch <- acpRPCResponse{err: err}
	}
	for _, att := range prompts {
		att.ch <- acpPromptResponse{Err: err}
	}
}

func (c *acpClient) enrichError(err error) error {
	if d := c.LastError(); d != "" {
		return withErrors(err, d)
	}
	return err
}

func (c *acpClient) keepError(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			c.errMu.Lock()
			c.errBounds = append(c.errBounds, buf[:n]...)
			if len(c.errBounds) > errACPSize {
				c.errBounds = append([]byte(nil), c.errBounds[len(c.errBounds)-errACPSize:]...)
			}
			c.errMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (c *acpClient) LastContext() (int64, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ctxUsed, c.ctxAt
}

func (c *acpClient) LastError() string {
	if c.errFile != "" {
		return readQueue(c.errFile, errACPSize)
	}
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return string(c.errBounds)
}

func (c *acpClient) Alive() bool {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *acpClient) Detached() bool { return c.detached }

func (c *acpClient) EnginePID() int { return c.enginePID }

func (c *acpClient) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	fn := c.shut
	c.mu.Unlock()
	_ = c.stdin.Close()
	if fn != nil {
		fn()
	}
}
