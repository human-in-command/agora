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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/state"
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

// -- real start (detached relay on Linux, otherwise direct pipes) -------------------------

func shortACPHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

func (a *Agent) acpEnginePaths(key string) (socket, errs, journal string, err error) {
	d := a.acpEnginesFolder()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", "", "", err
	}
	base := filepath.Join(d, shortACPHash(key))
	return base + ".sock", base + ".err", base + ".relais.log", nil
}

func (a *Agent) acpEnginesFolder() string {
	if a.enginesFolder != "" {
		return a.enginesFolder
	}
	return filepath.Join(state.For(a.home, runtime.GOOS).State, "gemini-moteurs")
}

// startRealACP: starts an `agy acp` server — through a detached relay outside
// the service's cgroup on Linux when possible (it survives restarts of the
// connector), otherwise through direct pipes in its own process group.
func (a *Agent) startRealACP(cfg acpConfig) (acpEngine, *persistedACPRelay, error) {
	argv, err := ACPCommand(cfg.Binary, cfg.Args)
	if err != nil {
		return nil, nil, err
	}
	if m, rel, errR := a.startRelayACP(cfg, argv); errR == nil {
		return m, rel, nil
	}
	m, err := startDirectACP(cfg, argv)
	return m, nil, err
}

func (a *Agent) startRelayACP(cfg acpConfig, engineArgv []string) (acpEngine, *persistedACPRelay, error) {
	if a.goos != "linux" || a.offService == nil || a.machine == nil {
		return nil, nil, errors.New("acp relay unavailable")
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil, nil, errors.New("executable not found")
	}
	socket, errs, relayJournal, err := a.acpEnginePaths(cfg.Key)
	if err != nil {
		return nil, nil, err
	}
	_ = os.Remove(socket)
	relayArgv := []string{self, "__relais-gemini", "--socket", socket, "--erreurs", errs,
		"--journal", relayJournal, "--"}
	relayArgv = append(relayArgv, engineArgv...)
	unit := fmt.Sprintf("odea-gemini-acp-%s-%d", shortACPHash(cfg.Key), time.Now().UnixNano())
	cmdArgv := a.offService(relayArgv, unit)
	if len(cmdArgv) == 0 || cmdArgv[0] == relayArgv[0] {
		return nil, nil, errors.New("systemd scope unavailable")
	}
	cmd := exec.Command(cmdArgv[0], cmdArgv[1:]...)
	cmd.Dir, cmd.Env = cfg.Folder, cfg.Env
	prepareTree(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	go func() { _ = cmd.Wait() }()

	end := time.Now().Add(acpSocketTimeout)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(end) {
			_ = stopPid(cmd.Process.Pid)
			return nil, nil, errors.New("gemini relay socket did not appear")
		}
		time.Sleep(acpSocketStep)
	}
	var banner acpRelayBanner
	var cli *acpClient
	cli, banner, err = a.plugACPSocket(cfg, socket, errs)
	if err != nil {
		_ = stopPid(cmd.Process.Pid)
		return nil, nil, err
	}
	rel := &persistedACPRelay{
		SystemdUnit: unit,
		Socket:      socket,
		Errors:      errs,
		PID:         banner.PID,
		Start:       banner.Start,
		EnginePID:   banner.Engine.PID,
		EngineStart: banner.Engine.Start,
	}
	cli.shut = func() { a.cutACPRelay(rel) }
	return cli, rel, nil
}

func (a *Agent) plugACPSocket(cfg acpConfig, socket, errs string) (*acpClient, acpRelayBanner, error) {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, acpRelayBanner{}, err
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, err
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, fmt.Errorf("missing relay banner: %w", err)
	}
	var b acpRelayBanner
	if json.Unmarshal(line, &b) != nil || b.Relay != 1 {
		_ = conn.Close()
		return nil, acpRelayBanner{}, fmt.Errorf("unreadable relay banner")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, err
	}
	cli := newACPClientFromStream(reader, conn, cfg, true, errs, nil, true)
	return cli, b, nil
}

func (a *Agent) cutACPRelay(rel *persistedACPRelay) {
	if rel == nil {
		return
	}
	if rel.PID > 0 && (rel.Start == "" || a.alive(rel.PID, rel.Start)) {
		stopRelayProcess(rel.PID, func() bool {
			return rel.Start != "" && a.alive(rel.PID, rel.Start)
		})
	}
	if rel.EnginePID > 0 && (rel.EngineStart == "" || a.alive(rel.EnginePID, rel.EngineStart)) {
		_ = stopPid(rel.EnginePID)
	}
	if rel.Socket != "" {
		_ = os.Remove(rel.Socket)
	}
	if rel.Errors != "" {
		_ = os.Remove(rel.Errors)
		_ = os.Remove(strings.TrimSuffix(rel.Errors, ".err") + ".relais.log")
	}
}

func startDirectACP(cfg acpConfig, argv []string) (acpEngine, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cfg.Folder, cfg.Env
	prepareTree(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	procFinished := make(chan struct{})
	reader := bufio.NewReader(stdout)
	cli := newACPClientFromStream(reader, stdin, cfg, false, "", nil, false)
	if cmd.Process != nil {
		cli.enginePID = cmd.Process.Pid
	}
	cli.shut = func() {
		_ = stopTree(cmd, procFinished)
	}
	errEnd := make(chan struct{})
	go func() {
		cli.keepError(stderr)
		close(errEnd)
	}()
	cli.launchReading(reader, func() {
		<-errEnd
		_ = cmd.Wait()
		close(procFinished)
		if cmd.Process != nil {
			_ = stopPid(cmd.Process.Pid)
		}
	})
	return cli, nil
}

// -- ACP orchestration of a conversation --------------------------------------------------

func isUnknownACPSession(err error) bool {
	var er *acpRPCError
	if !errors.As(err, &er) {
		return false
	}
	m := strings.ToLower(er.Message)
	return strings.Contains(m, "failed to read session") || strings.Contains(m, "not found") || strings.Contains(m, "unknown session")
}

func (a *Agent) acpLock(key string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acpLocks == nil {
		a.acpLocks = map[string]*sync.Mutex{}
	}
	m := a.acpLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		a.acpLocks[key] = m
	}
	return m
}

// ensureACPEngine: returns the warm ACP server of `c` (and its active
// `sessionId`), or starts it, initializes it (`initialize` + `session/new` or
// `session/resume`, carrying the resolved project MCP servers) and sets the
// conversation's model on it (`session/set_model`). When `initialMCP` is nil
// (engine restart / resume), global MCP policy and `<folder>/.mcp.json` are
// re-checked and resolved fresh before starting `agy acp`.
// Held under the ACP lock of the key: never two concurrent starts for the same
// session.
func (a *Agent) ensureACPEngine(c *conversation, bin, folder, role string, args []string, extraEnv map[string]string, initialMCP []map[string]any) (acpEngine, string, error) {
	mu := a.acpLock(c.Key)
	mu.Lock()
	defer mu.Unlock()

	a.mu.Lock()
	if c.Terminated {
		a.mu.Unlock()
		return nil, "", errors.New("conversation ended")
	}
	existing := c.acp
	conv := c.Conversation
	model := c.Model
	rel := c.ACPRelay
	a.mu.Unlock()

	if existing != nil && existing.Alive() && conv != "" {
		if rel == nil || rel.PlacedModel == model || model == "" {
			return existing, conv, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), acpCallTimeout)
		_, err := existing.Call(ctx, "session/set_model", map[string]any{"sessionId": conv, "modelId": model})
		cancel()
		if err != nil {
			existing.Close()
			a.forgetACPEngine(c, existing)
			return nil, "", err
		}
		a.mu.Lock()
		if c.ACPRelay != nil {
			c.ACPRelay.PlacedModel = model
		}
		a.mu.Unlock()
		a.persist()
		return existing, conv, nil
	}
	if existing != nil {
		existing.Close()
		a.forgetACPEngine(c, existing)
	}

	mcpServers := initialMCP
	if mcpServers == nil {
		if err := a.checkGlobalMCP(); err != nil {
			return nil, "", err
		}
		var err error
		mcpServers, err = a.prepareACPMCP(folder)
		if err != nil {
			return nil, "", fmt.Errorf("project MCP in %s: %w", folder, err)
		}
	}
	if mcpServers == nil {
		mcpServers = []map[string]any{}
	}

	a.mu.Lock()
	idSnap := *c
	a.mu.Unlock()
	sup := identity(&idSnap)
	cfg := acpConfig{
		Key:    c.Key,
		Binary: bin,
		Args:   args,
		Folder: folder,
		Env:    a.environment(extraEnv, role, sup),
		OnUsage: func(used int64) {
			a.noteACPContext(c, used)
		},
	}

	var m acpEngine
	var newRel *persistedACPRelay
	var err error
	if a.buildACP != nil {
		m, err = a.buildACP(cfg)
	} else {
		m, newRel, err = a.startRealACP(cfg)
	}
	if err != nil {
		return nil, "", err
	}

	failure := func(e error) (acpEngine, string, error) {
		m.Close()
		return nil, "", e
	}

	ctxInit, cancelInit := context.WithTimeout(context.Background(), acpCallTimeout)
	_, err = m.Call(ctxInit, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
	cancelInit()
	if err != nil {
		return failure(fmt.Errorf("initialize acp : %w", err))
	}

	sessionID := conv
	if sessionID != "" {
		ctxRes, cancelRes := context.WithTimeout(context.Background(), acpCallTimeout)
		resp, errR := m.Call(ctxRes, "session/resume", map[string]any{
			"sessionId": sessionID, "cwd": folder, "mcpServers": mcpServers,
		})
		cancelRes()
		if errR != nil {
			if !isUnknownACPSession(errR) {
				return failure(fmt.Errorf("session/resume %s : %w", sessionID, errR))
			}
			// As under agy -p: if agy's local database no longer knows the conversation,
			// open a new session and log it.
			ctxNew, cancelNew := context.WithTimeout(context.Background(), acpCallTimeout)
			repN, errN := m.Call(ctxNew, "session/new", map[string]any{"cwd": folder, "mcpServers": mcpServers})
			cancelNew()
			if errN != nil {
				return failure(fmt.Errorf("session/new after missing resume: %w", errN))
			}
			fresh, _ := repN["sessionId"].(string)
			if !ConversationRe.MatchString(fresh) {
				return failure(errors.New("acp session/new without readable sessionId"))
			}
			a.linkAfterResume(c, sessionID, fresh)
			sessionID = fresh
		} else if s, _ := resp["sessionId"].(string); ConversationRe.MatchString(s) {
			if s != sessionID {
				a.linkAfterResume(c, sessionID, s)
			}
			sessionID = s
		}
	} else {
		ctxNew, cancelNew := context.WithTimeout(context.Background(), acpCallTimeout)
		resp, errN := m.Call(ctxNew, "session/new", map[string]any{"cwd": folder, "mcpServers": mcpServers})
		cancelNew()
		if errN != nil {
			return failure(fmt.Errorf("session/new acp : %w", errN))
		}
		s, _ := resp["sessionId"].(string)
		if !ConversationRe.MatchString(s) {
			return failure(errors.New("acp session/new without readable sessionId"))
		}
		sessionID = s
		a.attach(c, sessionID, "session/new acp")
	}

	if model != "" {
		ctxMod, cancelMod := context.WithTimeout(context.Background(), acpCallTimeout)
		_, errM := m.Call(ctxMod, "session/set_model", map[string]any{"sessionId": sessionID, "modelId": model})
		cancelMod()
		if errM != nil {
			return failure(fmt.Errorf("session/set_model %s : %w", model, errM))
		}
	}

	a.mu.Lock()
	if c.Terminated {
		a.mu.Unlock()
		m.Close()
		return nil, "", errors.New("conversation ended during acp startup")
	}
	c.acp = m
	if newRel != nil {
		newRel.ACPSession = sessionID
		newRel.PlacedModel = model
		if c.inACPTurn && c.promptIDACP > 0 {
			sa := c.acpStepBefore
			newRel.InFlightTurn = true
			newRel.First = c.awaitsFirst
			newRel.PromptID = c.promptIDACP
			newRel.StepBefore = &sa
			newRel.InFlightMessages = append([]string(nil), c.acpMessages...)
		}
		c.ACPRelay = newRel
	}
	a.mu.Unlock()
	a.persist()
	return m, sessionID, nil
}

func (a *Agent) forgetACPEngine(c *conversation, m acpEngine) {
	a.mu.Lock()
	if c.acp == m {
		c.acp = nil
		c.ACPRelay = nil
	}
	a.mu.Unlock()
	a.persist()
}

// liveACPRelay: true if and only if the conversation is held by a detached
// relay whose relay process AND `agy acp` engine are still alive (the case of an
// in-place restart where the new connector has just evicted our socket).
func (a *Agent) liveACPRelay(c *conversation) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	rel := c.ACPRelay
	a.mu.Unlock()
	if rel == nil || rel.PID <= 0 || rel.EnginePID <= 0 {
		return false
	}
	return a.alive(rel.PID, rel.Start) && a.alive(rel.EnginePID, rel.EngineStart)
}

// forgetACPEngineIfDead: after an observed closing of the ACP stream
// (`!m.Alive()`), detaches `m` in memory, but only purges `c.ACPRelay` on disk
// if the relay or its engine is really dead (prevents a former connector evicted
// by an update from overwriting the new one's `gemini_agy.json`).
func (a *Agent) forgetACPEngineIfDead(c *conversation, m acpEngine) {
	if a.liveACPRelay(c) {
		a.mu.Lock()
		if c.acp == m {
			c.acp = nil
		}
		a.mu.Unlock()
		return
	}
	a.forgetACPEngine(c, m)
}

func (a *Agent) closeACPEngineOf(c *conversation) bool {
	a.mu.Lock()
	m := c.acp
	rel := c.ACPRelay
	inFlight := c.inACPTurn || (rel != nil && rel.InFlightTurn)
	c.acp = nil
	c.inACPTurn = false
	c.promptIDACP = 0
	c.acpStepBefore = -1
	c.acpMessages = nil
	c.ACPRelay = nil
	a.mu.Unlock()
	a.persist()
	if m != nil {
		m.Close()
		return inFlight || true
	}
	if rel != nil {
		wasAlive := a.alive(rel.PID, rel.Start) || a.alive(rel.EnginePID, rel.EngineStart)
		a.cutACPRelay(rel)
		return wasAlive
	}
	return false
}

// noteACPContext: updates the context fill live on each `usage_update`
// notification of agy acp.
func (a *Agent) noteACPContext(c *conversation, used int64) {
	if used <= 0 {
		return
	}
	a.mu.Lock()
	if c.Tokens == nil {
		c.Tokens = &geminiTokens{}
	}
	c.Tokens.Context = used
	c.Tokens.ContextAt = nowISO()
	a.mu.Unlock()
}

// noteACPTokens: adds the tokens consumed by a finished `session/prompt`
// (already a per-turn delta in `agy acp`) and persists the state. The last
// transcript step is read outside a.mu (snapshot, disk I/O, reconcile).
func (a *Agent) noteACPTokens(c *conversation, u *acpPromptUsage) {
	a.mu.Lock()
	conv := c.Conversation
	a.mu.Unlock()

	lastStep := -1
	if conv != "" {
		lastStep = a.lastTranscriptStep(conv)
	}

	a.mu.Lock()
	if c.Tokens == nil {
		c.Tokens = &geminiTokens{}
	}
	if u != nil {
		c.Tokens.Input += u.InputTokens
		c.Tokens.Output += u.OutputTokens + u.ThoughtTokens
		c.Tokens.CacheRead += u.CachedReadTokens
		c.Tokens.CacheWrite += u.CachedWriteTokens
		c.Tokens.Turns++
	}
	// Reconcile: the per-turn usage confirms all steps of the turn already
	// reported live through transcript.jsonl; accumulated steps at or below
	// the confirmed floor leave the accumulator (each token counted once).
	if c.Conversation == conv && lastStep >= 0 {
		if c.LastConfirmedStep == nil || *c.LastConfirmedStep < lastStep {
			c.LastConfirmedStep = &lastStep
		}
		floor := -1
		if c.LastConfirmedStep != nil {
			floor = *c.LastConfirmedStep
		}
		for step := range c.inFlightSteps {
			if step <= floor {
				delete(c.inFlightSteps, step)
			}
		}
	}
	if c.acp != nil {
		if used, at := c.acp.LastContext(); used > 0 {
			c.Tokens.Context = used
			c.Tokens.ContextAt = at
		}
	}
	a.mu.Unlock()
	a.persist()
}

var lastGlobalPromptID atomic.Int64

func advanceSeq(seq *atomic.Int64, id int64) {
	for {
		cur := seq.Load()
		if id <= cur || seq.CompareAndSwap(cur, id) {
			return
		}
	}
}

func advancePromptID(id int64) {
	advanceSeq(&lastGlobalPromptID, id)
}

// nextPromptID: a strictly monotonic JSON-RPC identifier (including beyond
// 1000 calls within the same millisecond, or if the NTP clock goes backwards),
// essential so that `handleUpdate` always routes to the latest prompt.
func nextPromptID() int64 {
	base := time.Now().UnixMilli() * 1000
	for {
		prev := lastGlobalPromptID.Load()
		next := base
		if next <= prev {
			next = prev + 1
		}
		if lastGlobalPromptID.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func (a *Agent) beginACPTurn(c *conversation, promptID int64, first bool, ids []string, stepBefore int) {
	a.mu.Lock()
	c.inACPTurn = true
	c.promptIDACP = promptID
	if promptID > c.lastACPPromptID {
		c.lastACPPromptID = promptID
	}
	c.acpStepBefore = stepBefore
	// Pre-upgrade baseline: a session that already has confirmed turns but no
	// confirmed step floor must not re-count its historical transcript as in
	// flight; stepBefore (observed just before this prompt) becomes that
	// floor (persisted below with the turn state).
	if c.LastConfirmedStep == nil && c.Tokens != nil && c.Tokens.Turns > 0 && stepBefore >= 0 {
		sb := stepBefore
		c.LastConfirmedStep = &sb
	}
	c.TurnSince = nowISO()
	c.acpMessages = append([]string(nil), ids...)
	if c.ACPRelay != nil {
		sa := stepBefore
		c.ACPRelay.InFlightTurn = true
		c.ACPRelay.First = first
		c.ACPRelay.PromptID = promptID
		c.ACPRelay.StepBefore = &sa
		c.ACPRelay.InFlightMessages = append([]string(nil), ids...)
	}
	a.mu.Unlock()
	a.persist()
}

func (a *Agent) finishACPTurn(c *conversation, promptID int64) {
	a.mu.Lock()
	conv := c.Conversation
	matches := promptID == 0 || c.promptIDACP == promptID
	a.mu.Unlock()

	endStep := -1
	if matches && conv != "" {
		endStep = a.lastTranscriptStep(conv)
	}

	a.mu.Lock()
	modified := false
	// if a new session/prompt (ACP steering) has already replaced `promptID` while it
	// was waiting for a background task, closing the old `promptID` never lowers the
	// state of the new one (and if the new one has already finished too, does not
	// rewrite `TurnEnd`).
	if promptID == 0 || c.promptIDACP == promptID {
		c.inACPTurn = false
		c.promptIDACP = 0
		c.acpStepBefore = -1
		c.acpMessages = nil
		c.TurnEnd = a.now().UTC().Format("2006-01-02T15:04:05.000000Z")
		if endStep >= 0 {
			sf := endStep
			c.TurnEndStep = &sf
		}
		modified = true
	}
	if c.ACPRelay != nil && c.ACPRelay.PromptID == promptID {
		c.ACPRelay.InFlightTurn = false
		c.ACPRelay.First = false
		c.ACPRelay.PromptID = 0
		c.ACPRelay.StepBefore = nil
		c.ACPRelay.InFlightMessages = nil
		modified = true
	}
	a.mu.Unlock()
	if modified {
		a.persist()
	}
}

// finishEvictedACPTurn: only cleans the in-memory state of a turn when our relay
// socket has been evicted by a new connector while the detached relay and
// `agy acp` are still alive (never touches `gemini_agy.json`).
func (a *Agent) finishEvictedACPTurn(c *conversation, promptID int64) {
	a.mu.Lock()
	if promptID == 0 || c.promptIDACP == promptID {
		c.inACPTurn = false
		c.promptIDACP = 0
		c.acpStepBefore = -1
		c.acpMessages = nil
	}
	a.mu.Unlock()
}

// noteACPInjection: called when `PostInvocation` injects messages
// (`force_continue`) into an active ACP turn. Moves `acpStepBefore` forward so
// that a following message arriving a few milliseconds later does not take the
// `PLANNER_RESPONSE` preceding the hook for the end of a turn at rest.
func (a *Agent) noteACPInjection(c *conversation) {
	if c == nil {
		return
	}
	a.mu.Lock()
	inTurn := c.inACPTurn && !c.Terminated
	promptID := c.promptIDACP
	conv := c.Conversation
	a.mu.Unlock()
	if !inTurn || conv == "" {
		return
	}
	path := a.transcriptPath(conv)
	if path == "" {
		return
	}
	working, _, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10))
	if !known || lastStep < 0 {
		return
	}
	target := lastStep
	if working {
		target = lastStep + 1
	}
	modified := false
	a.mu.Lock()
	if c.inACPTurn && c.promptIDACP == promptID && target > c.acpStepBefore {
		c.acpStepBefore = target
		if c.ACPRelay != nil && c.ACPRelay.PromptID == promptID {
			sa := target
			c.ACPRelay.StepBefore = &sa
			modified = true
		}
	}
	a.mu.Unlock()
	if modified {
		a.persist()
	}
}

// followFirstACPTurn: runs the first turn of a spawn in `agy acp`, keeps the
// engine alive for its background tasks / subagents and the following turns, then
// wakes delivery if messages were waiting.
func (a *Agent) followFirstACPTurn(c *conversation, bin, prompt string, args []string, extraEnv map[string]string, initialMCP []map[string]any) {
	promptID := nextPromptID()
	a.beginACPTurn(c, promptID, true, nil, -1)
	evicted := false
	defer func() {
		if evicted {
			a.finishEvictedACPTurn(c, promptID)
			a.mu.Lock()
			c.awaitsFirst = false
			a.mu.Unlock()
			return
		}
		a.finishACPTurn(c, promptID)
		a.mu.Lock()
		c.awaitsFirst = false
		stillActive := c.inACPTurn
		a.mu.Unlock()
		if !stillActive {
			if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
				l.restart()
			}
		}
	}()

	m, sessionID, err := a.ensureACPEngine(c, bin, c.Folder, c.Role, args, extraEnv, initialMCP)
	if err != nil {
		a.mu.Lock()
		finished := c.Terminated
		a.mu.Unlock()
		if finished {
			a.journal("spawn %s: ended during acp startup", c.Job)
			return
		}
		a.journal("spawn %s: failed to start first acp turn: %v", c.Job, contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			a.TurnGaveUp(c.Key, true, err.Error())
		} else {
			a.TurnFailed(c.Key, true, err.Error())
		}
		return
	}
	// As soon as `session/new` succeeds, `c.Conversation` is attached: lifting
	// `awaitsFirst` and reading `acpStepBefore` also allows immediate steering if the
	// first turn itself starts a background task then writes `Done.`.
	stepBefore := a.lastTranscriptStep(sessionID)
	a.mu.Lock()
	if c.promptIDACP == promptID {
		c.acpStepBefore = stepBefore
		if c.ACPRelay != nil {
			sa := stepBefore
			c.ACPRelay.InFlightTurn = true
			c.ACPRelay.First = true
			c.ACPRelay.PromptID = promptID
			c.ACPRelay.StepBefore = &sa
		}
	}
	c.awaitsFirst = false
	a.mu.Unlock()
	a.persist()

	ch, err := m.Prompt(promptID, sessionID, prompt, nil)
	if err != nil {
		m.Close()
		a.forgetACPEngine(c, m)
		a.journal("spawn %s: failed to send first acp prompt (conversation %s): %v", c.Job, sessionID, contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			a.TurnGaveUp(c.Key, true, err.Error())
		} else {
			a.TurnFailed(c.Key, true, err.Error())
		}
		return
	}
	resp := <-ch
	a.mu.Lock()
	finished := c.Terminated
	a.mu.Unlock()
	if finished {
		a.journal("spawn %s: ended during first acp turn", c.Job)
		return
	}
	if resp.Err != nil {
		if !m.Alive() {
			evicted = a.liveACPRelay(c)
			a.forgetACPEngineIfDead(c, m)
		}
		a.journal("spawn %s: first acp turn failed (conversation %s): %v", c.Job, sessionID, contract.JournalCause(resp.Err.Error()))
		if !evicted {
			if contract.ModelGone(resp.Err.Error()) {
				a.TurnGaveUp(c.Key, true, resp.Err.Error())
			} else {
				a.TurnFailed(c.Key, true, resp.Err.Error())
			}
		}
		return
	}
	a.noteACPTokens(c, resp.Usage)
	a.noteModel(c)
	a.journal("launch %s: first turn completed (acp, conversation %s, %s)", c.Job, sessionID, a.saidReply(c, resp.Text))
}

// acpTurn: delivers a batch of messages through `session/prompt` on the
// conversation's ACP server (started and resumed by `session/resume` if it was not
// running yet; or sent as steering if the previous prompt was waiting for a
// background task).
//
// Double steering fix: once the `session/prompt` is sent, waiting for the
// JSON-RPC response (`<-ch`) runs in the background (`a.inBackground`) rather than
// blocking `agentDelivery.push` (`l.inProgress = true`). While the model runs its
// active step, `busyForDelivery` is true and protects the current turn; as soon
// as the model writes `Done.` while a background task holds `<-ch`, a 2nd, 3rd…
// Nth steering goes out at once.
func (l *agentDelivery) acpTurn(c *conversation, bin, folder, role, text string, ids []string, batch []entry) int {
	a := l.tool
	m, sessionID, err := a.ensureACPEngine(c, bin, folder, role, a.confArgs(), a.confEnv(), nil)
	if err != nil {
		a.mu.Lock()
		finished := c.Terminated
		a.mu.Unlock()
		if finished {
			return turnAbandon
		}
		a.journal("conversation %s: acp resume failed (%v)", l.key, contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			// the provider withdrew the model: no retry — the batch is dropped
			// (turnAbandon), the session state says what to do
			a.TurnGaveUp(l.key, false, err.Error())
			return turnAbandon
		}
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}

	stepBefore := a.lastTranscriptStep(sessionID)
	promptID := nextPromptID()
	a.beginACPTurn(c, promptID, false, ids, stepBefore)

	var seenEntry atomic.Bool
	confirm := func() {
		if seenEntry.CompareAndSwap(false, true) {
			l.confirmACPEntry(ids)
		}
	}
	ch, err := m.Prompt(promptID, sessionID, text, confirm)
	if err != nil {
		a.finishACPTurn(c, promptID)
		m.Close()
		a.forgetACPEngine(c, m)
		if contract.ModelGone(err.Error()) {
			// the provider withdrew the model: no retry — the batch is dropped
			// (turnAbandon), the session state says what to do
			a.journal("conversation %s: acp prompt send failed, model gone (%v), %d message(s) dropped", l.key, contract.JournalCause(err.Error()), len(ids))
			a.TurnGaveUp(l.key, false, err.Error())
			return turnAbandon
		}
		a.journal("conversation %s: acp prompt send failed (%v), %d message(s) requeued", l.key, contract.JournalCause(err.Error()), len(ids))
		a.TurnFailed(l.key, false, err.Error())
		return turnFailed
	}
	a.journal("conversation %s: acp turn started (conversation %s)", l.key, sessionID)

	a.inBackground(func() {
		evicted := false
		defer func() {
			if evicted {
				a.finishEvictedACPTurn(c, promptID)
				return
			}
			a.finishACPTurn(c, promptID)
			a.mu.Lock()
			stillActive := c.inACPTurn
			a.mu.Unlock()
			if !stillActive {
				l.restart()
			}
		}()
		resp := <-ch
		a.mu.Lock()
		finished := c.Terminated
		replaces := c.lastACPPromptID > promptID
		a.mu.Unlock()
		if finished {
			l.releaseInFlight(batch)
			return
		}
		if resp.Err != nil {
			if !m.Alive() {
				evicted = a.liveACPRelay(c)
				a.forgetACPEngineIfDead(c, m)
			}
			if replaces {
				// This prompt had already finished its model step in transcript.jsonl when a
				// later steering replaced it: its messages did enter, never stack them again nor
				// penalize the queue.
				confirm()
				l.releaseInFlight(batch)
				return
			}
			if evicted {
				l.releaseInFlight(batch)
				return
			}
			if contract.ModelGone(resp.Err.Error()) {
				// the provider withdrew the model: no retry — gave up, and the
				// batch is dropped (released: not requeued, not acknowledged;
				// after a restart the unacked ids come back once)
				a.journal("conversation %s: acp turn failed, model gone (conversation %s), %d message(s) dropped: %v",
					l.key, sessionID, len(ids), contract.JournalCause(resp.Err.Error()))
				a.TurnGaveUp(l.key, false, resp.Err.Error())
				l.releaseInFlight(batch)
				return
			}
			if !OutOfCreditSign(resp.Err.Error()) {
				a.TurnFailed(l.key, false, resp.Err.Error())
			} else {
				a.mu.Lock()
				cb := a.onPlan
				a.mu.Unlock()
				if cb != nil {
					detail := resp.Err.Error()
					if len(detail) > 120 {
						detail = detail[:120]
					}
					cb("google", "5h", time.Time{}, detail)
				}
			}
			a.journal("conversation %s: acp turn failed (conversation %s), %d message(s): %v",
				l.key, sessionID, len(ids), contract.JournalCause(resp.Err.Error()))
			l.failInFlightACP(batch, seenEntry.Load())
			return
		}
		confirm()
		a.TurnSucceeded(l.key)
		l.releaseInFlight(batch)
		a.noteACPTokens(c, resp.Usage)
		a.noteModel(c)
		a.journal("conversation %s: acp turn completed (conversation %s, %s)", l.key, sessionID, a.saidReply(c, resp.Text))
	})
	return turnInFlight
}

// -- re-adoption of ACP relays when the connector starts ----------------------------------

func (a *Agent) resumeACPRelay() {
	a.mu.Lock()
	var list []*conversation
	for _, c := range a.convs {
		if c != nil && c.ACPRelay != nil {
			list = append(list, c)
		}
	}
	a.mu.Unlock()
	for _, c := range list {
		a.adoptACPRelay(c)
	}
}

func (a *Agent) adoptACPRelay(c *conversation) {
	a.mu.Lock()
	rel := c.ACPRelay
	finished := c.Terminated
	a.mu.Unlock()
	if rel == nil {
		return
	}
	if finished {
		a.cutACPRelay(rel)
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}
	if !a.alive(rel.PID, rel.Start) || !a.alive(rel.EnginePID, rel.EngineStart) {
		a.journal("conversation %s: acp relay assumed dead (pid %d); will resume via session/resume on next message",
			c.Key, rel.PID)
		a.cutACPRelay(rel)
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}

	cut := func() { a.cutACPRelay(rel) }
	conn, err := net.DialTimeout("unix", rel.Socket, 5*time.Second)
	if err != nil {
		a.journal("conversation %s: acp relay socket unreachable (%v); will resume on next message", c.Key, err)
		cut()
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	_ = conn.SetReadDeadline(time.Time{})
	var banner acpRelayBanner
	if err != nil || json.Unmarshal(line, &banner) != nil || banner.Relay != 1 ||
		banner.PID != rel.PID || banner.Start != rel.Start ||
		banner.Engine.PID != rel.EnginePID || banner.Engine.Start != rel.EngineStart {
		_ = conn.Close()
		cut()
		a.mu.Lock()
		c.ACPRelay = nil
		a.mu.Unlock()
		a.persist()
		return
	}

	cfg := acpConfig{
		Key:     c.Key,
		OnUsage: func(used int64) { a.noteACPContext(c, used) },
	}
	cli := newACPClientFromStream(reader, conn, cfg, true, rel.Errors, cut, false)

	var adoptedCh <-chan acpPromptResponse
	promptID := rel.PromptID
	first := rel.First
	msgs := append([]string(nil), rel.InFlightMessages...)
	stepBefore := -1
	if rel.StepBefore != nil {
		stepBefore = *rel.StepBefore
	}
	if rel.InFlightTurn && promptID > 0 {
		a.mu.Lock()
		c.inACPTurn = true
		c.promptIDACP = promptID
		if promptID > c.lastACPPromptID {
			c.lastACPPromptID = promptID
		}
		c.acpStepBefore = stepBefore
		c.acpMessages = msgs
		if first && c.Conversation == "" && rel.ACPSession == "" {
			c.awaitsFirst = true
		}
		if c.TurnSince == "" {
			c.TurnSince = nowISO()
		}
		a.mu.Unlock()
		adoptedCh = cli.WatchAdoptedPrompt(promptID, func() {
			a.acknowledgeMessages(c, msgs)
		})
	}
	a.mu.Lock()
	c.acp = cli
	if rel.ACPSession != "" && c.Conversation == "" {
		c.Conversation = rel.ACPSession
	}
	a.mu.Unlock()

	// Start reading AFTER the watcher is registered: the buffer replayed by the relay
	// goes through handleLine without losing anything.
	cli.launchReading(reader, nil)
	a.journal("conversation %s: agy acp server readopted (relay %d, engine %d, turn in flight: %v)",
		c.Key, rel.PID, rel.EnginePID, adoptedCh != nil)

	if adoptedCh != nil {
		a.inBackground(func() {
			resp := <-adoptedCh
			evicted := resp.Err != nil && !cli.Alive() && a.liveACPRelay(c)
			if evicted {
				a.finishEvictedACPTurn(c, promptID)
				a.forgetACPEngineIfDead(c, cli)
				return
			}
			a.finishACPTurn(c, promptID)
			if first {
				a.mu.Lock()
				c.awaitsFirst = false
				a.mu.Unlock()
			}
			if resp.Err == nil {
				a.noteACPTokens(c, resp.Usage)
				a.noteModel(c)
				if !first && len(msgs) > 0 {
					a.acknowledgeMessages(c, msgs)
				}
				a.journal("conversation %s: readopted acp turn completed (%s)", c.Key, a.saidReply(c, resp.Text))
			} else {
				if !cli.Alive() {
					a.forgetACPEngineIfDead(c, cli)
				}
				a.journal("conversation %s: readopted acp turn failed: %v", c.Key, contract.JournalCause(resp.Err.Error()))
				switch {
				case contract.ModelGone(resp.Err.Error()):
					a.TurnGaveUp(c.Key, first, resp.Err.Error())
				case first || !OutOfCreditSign(resp.Err.Error()):
					a.TurnFailed(c.Key, first, resp.Err.Error())
				}
			}
			a.mu.Lock()
			stillActive := c.inACPTurn
			a.mu.Unlock()
			if !stillActive {
				if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
					l.restart()
				}
			}
		})
	}
}
