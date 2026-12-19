package opencode

// A turn that takes messages while it runs. `opencode run` alone is closed to
// them; attached to a server (`opencode run --attach <url>`) it is not: a
// message posted to the server (`POST /session/{id}/prompt_async`) is seen by
// the same turn after the tool in flight (measured on 1.19.6). So a turn is a
// small detached helper — `odea __relais-opencode` — that
//
//  1. starts `opencode serve` on 127.0.0.1, on a free port, behind a password
//     of the turn (OPENCODE_SERVER_PASSWORD, never an argument, never logged),
//  2. runs `opencode run --attach <url> …` with the helper's own output files
//     (the turn's events and log are where they always were, the server's log
//     too: the quota refusals are read from it),
//  3. at the end of the run, writes down which messages of the session the
//     server answered, then stops the server.
//
// A server that does not start leaves the turn as it was: `opencode run` alone.
// The helper is detached like the other relays: a restart of the connector does
// not touch the turn; the connector finds the server again in the helper's file.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"agora/connector/internal/tools/turnspine"
)

// Placeholders of the helper's command, filled from the turn's error file when the
// turn starts (the paths are not known before).
const (
	phServerFile   = "{server-file}"
	phPasswordFile = "{password-file}"
	phOut          = "{turn-out}"
	relayCommand   = "__relais-opencode"
	serverUser     = "opencode"
	passwordEnv    = "OPENCODE_SERVER_PASSWORD"
	userEnv        = "OPENCODE_SERVER_USERNAME"
	serverReady    = 20 * time.Second
	serverStopWait = 3 * time.Second
	drainQuiet     = 1500 * time.Millisecond
	drainMax       = 10 * time.Minute
)

// serverFile: what the helper tells of its server.
type serverFile struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

// relayWrap (pure): the helper's command around a run command (`bin run …`).
func relayWrap(self string, runCmd []string) []string {
	argv := []string{self, relayCommand, "--bin", runCmd[0], "--server-file", phServerFile,
		"--password-file", phPasswordFile, "--out", phOut, "--"}
	return append(argv, runCmd[1:]...)
}

// isServerLaunch (pure): the command starts the helper.
func isServerLaunch(argv []string) bool {
	for _, a := range argv {
		if a == relayCommand {
			return true
		}
	}
	return false
}

// turnFiles (pure): the files of a turn behind a server, derived from its error file.
func turnFiles(errs string) (serverPath, passwordPath string) {
	base := strings.TrimSuffix(errs, ".err")
	return base + ".server", base + ".password"
}

// fillServerPaths (pure): the helper command with its files.
func fillServerPaths(argv []string, errs, out string) []string {
	server, password := turnFiles(errs)
	res := make([]string, len(argv))
	for i, a := range argv {
		switch a {
		case phServerFile:
			a = server
		case phPasswordFile:
			a = password
		case phOut:
			a = out
		}
		res[i] = a
	}
	return res
}

// attachArgs (pure): the run arguments with `--attach <url>` right after `run`.
func attachArgs(runArgs []string, url string) []string {
	if len(runArgs) == 0 {
		return runArgs
	}
	out := []string{runArgs[0], "--attach", url}
	return append(out, runArgs[1:]...)
}

type helperOptions struct{ bin, serverFile, passwordFile, out string }

// readHelperArgs: --bin, --server-file, --password-file, --out, then "--" and the run arguments.
func readHelperArgs(argv []string) (helperOptions, []string, error) {
	var o helperOptions
	var run []string
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "--bin", "--server-file", "--password-file", "--out":
			if i+1 >= len(argv) {
				return o, nil, errors.New(argv[i] + ": missing value")
			}
			i++
			switch argv[i-1] {
			case "--bin":
				o.bin = argv[i]
			case "--server-file":
				o.serverFile = argv[i]
			case "--password-file":
				o.passwordFile = argv[i]
			case "--out":
				o.out = argv[i]
			}
		case "--":
			run = argv[i+1:]
			i = len(argv)
		default:
			return o, nil, errors.New("unknown argument: " + argv[i])
		}
	}
	if o.bin == "" || len(run) == 0 || run[0] != "run" {
		return o, nil, errors.New(`requires --bin and "-- run …"`)
	}
	return o, run, nil
}

// ServerTurnMain: the helper, from the start of the server to its stop. The password
// comes from the environment the connector gave (never an argument).
func ServerTurnMain(argv []string) int {
	o, run, err := readHelperArgs(argv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "opencode relay:", err)
		return 2
	}
	// Signals are taken from the very start: a turn stopped while its server comes up
	// leaves nothing behind.
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	var runCmd atomicCmd
	done := make(chan struct{})
	defer close(done) // the relay of signals ends with the helper
	go func() {
		select {
		case s := <-sig:
			close(stop)
			if c := runCmd.get(); c != nil {
				_ = c.Process.Signal(s)
			}
		case <-done:
		}
	}()
	defer signal.Stop(sig)

	pw := os.Getenv(passwordEnv)
	var srv *exec.Cmd
	url := ""
	if pw != "" && o.serverFile != "" {
		srv, url = startServer(o, pw, stop)
	}
	select {
	case <-stop:
		stopServer(srv, o)
		return 143
	default:
	}
	if srv != nil {
		run = attachArgs(run, url)
	}
	cmd := exec.Command(o.bin, run...)
	cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdout, os.Stderr, os.Environ()
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "opencode relay: run did not start:", err)
		stopServer(srv, o)
		return 1
	}
	runCmd.set(cmd)
	waitErr := cmd.Wait()
	if srv != nil {
		finishServer(o, url, pw, stop)
	}
	stopServer(srv, o)
	if waitErr == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		return ee.ExitCode()
	}
	return 1
}

// atomicCmd: the run command, set once it has started, read by the signal relay.
type atomicCmd struct {
	mu sync.Mutex
	c  *exec.Cmd
}

func (a *atomicCmd) set(c *exec.Cmd) { a.mu.Lock(); a.c = c; a.mu.Unlock() }
func (a *atomicCmd) get() *exec.Cmd  { a.mu.Lock(); defer a.mu.Unlock(); return a.c }

// listenLine: the line `opencode serve` prints when it listens.
var listenLine = regexp.MustCompile(`listening on (http://127\.0\.0\.1:[0-9]+)`)

// startServer: `opencode serve` on a port the server chooses itself (it says which),
// proved to be OUR server before anything is sent to it: it answers 401 without the
// turn's password and 200 with it. nil when it does not come up.
func startServer(o helperOptions, pw string, stop <-chan struct{}) (*exec.Cmd, string) {
	cmd := exec.Command(o.bin, serveArgs()...)
	cmd.Stderr, cmd.Env = os.Stderr, append(os.Environ(), userEnv+"="+serverUser)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, ""
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "opencode relay: server did not start:", err)
		return nil, ""
	}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintln(os.Stderr, line)
			if m := listenLine.FindStringSubmatch(line); m != nil {
				select {
				case found <- m[1]:
				default:
				}
			}
		}
	}()
	fail := func(why string) (*exec.Cmd, string) {
		fmt.Fprintln(os.Stderr, "opencode relay:", why)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, ""
	}
	var url string
	select {
	case url = <-found:
	case <-stop:
		return fail("stopped while the server came up")
	case <-time.After(serverReady):
		return fail("server not ready, the turn runs without it")
	}
	if !ownServer(&http.Client{Timeout: 5 * time.Second}, url, pw) {
		return fail("the answering server is not this turn's own, the turn runs without it")
	}
	b, _ := json.Marshal(serverFile{URL: url, PID: cmd.Process.Pid})
	if writeFileAtomic(o.serverFile, b) != nil {
		return fail("server file not written")
	}
	return cmd, url
}

// ownServer: whether what answers at `url` knows the password of this turn — and
// refuses a request without it. Nothing else is sent to a server before this holds.
func ownServer(hc *http.Client, url, pw string) bool {
	probe := func(auth bool) int {
		req, err := http.NewRequest(http.MethodGet, url+"/api/health", nil)
		if err != nil {
			return 0
		}
		if auth {
			req.SetBasicAuth(serverUser, pw)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	return probe(false) == http.StatusUnauthorized && probe(true) == http.StatusOK
}

// finishServer: the run is over. The turn is first CLOSED (no more message is handed to
// it: the connector refuses from then on), then what the server still has to answer is
// waited for — a message posted in the last instant is answered, not killed with the
// server — and the messages answered are written down.
func finishServer(o helperOptions, url, pw string, stop <-chan struct{}) {
	if o.serverFile != "" {
		_ = os.WriteFile(turnClosedPath(o.serverFile), []byte("closed"), 0o600)
	}
	hc := &http.Client{Timeout: 5 * time.Second}
	sid := ""
	if b, err := os.ReadFile(o.out); err == nil {
		sid = ParseOutput(string(b)).Session
	}
	if sid == "" {
		return
	}
	var msgs []sessionMessage
	var err error
	end := time.Now().Add(drainMax)
	time.Sleep(drainQuiet) // posts in flight at the closing land before we look
	for {
		if msgs, err = fetchMessages(hc, url, pw, sid, 0); err == nil && settled(msgs) {
			break
		}
		if time.Now().After(end) {
			break
		}
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
		}
	}
	if err != nil {
		return // no complete record: the connector decides nothing from it
	}
	appendAnswered(o.out, sid, msgs)
}

// appendAnswered: one `odea_entered` line per answered message carrying a hand marker, then
// the line that says the record is complete.
func appendAnswered(out, sid string, msgs []sessionMessage) {
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	w := bufio.NewWriter(f)
	for _, line := range enteredLines(sid, msgs) {
		_, _ = w.WriteString(line + "\n")
	}
	_, _ = w.WriteString(`{"type":"odea_entered_done"}` + "\n")
	_ = w.Flush()
}

// serveArgs (pure): the server's arguments — local only, its log on the error output
// at the level the quota refusals are read from (the model calls are the server's now).
func serveArgs() []string {
	return []string{"serve", "--hostname", "127.0.0.1", "--port", "0", "--print-logs", "--log-level", "ERROR"}
}

func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// stopServer: the server and the helper's files go with the run.
func stopServer(srv *exec.Cmd, o helperOptions) {
	if srv != nil {
		_ = srv.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = srv.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(serverStopWait):
			_ = srv.Process.Kill()
			<-done
		}
	}
	if o.serverFile != "" {
		_ = os.Remove(o.serverFile)
		_ = os.Remove(turnClosedPath(o.serverFile))
	}
	if o.passwordFile != "" {
		_ = os.Remove(o.passwordFile)
	}
}

// sessionMessage: a message of a session as the server lists it.
type sessionMessage struct {
	ID       string
	Role     string
	ParentID string
	Text     string
	// Done: an assistant message whose answer is complete.
	Done bool
}

// fetchMessages: `GET /session/{id}/message` — the last `limit` messages (0: all of them).
func fetchMessages(hc *http.Client, url, pw, sid string, limit int) ([]sessionMessage, error) {
	target := url + "/session/" + sid + "/message"
	if limit > 0 {
		target += "?limit=" + strconv.Itoa(limit)
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(serverUser, pw)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("messages: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return parseMessages(raw)
}

// parseMessages (pure): the server's listing of a session.
func parseMessages(raw []byte) ([]sessionMessage, error) {
	var list []struct {
		Info struct {
			ID       string `json:"id"`
			Role     string `json:"role"`
			ParentID string `json:"parentID"`
			Time     struct {
				Completed *float64 `json:"completed"`
			} `json:"time"`
		} `json:"info"`
		Parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]sessionMessage, 0, len(list))
	for _, m := range list {
		var text []string
		for _, p := range m.Parts {
			if p.Type == "text" && p.Text != "" {
				text = append(text, p.Text)
			}
		}
		out = append(out, sessionMessage{ID: m.Info.ID, Role: m.Info.Role, ParentID: m.Info.ParentID, Text: strings.Join(text, "\n"),
			Done: m.Info.Time.Completed != nil})
	}
	return out, nil
}

// answeredUsers (pure): the user messages a step of the model started after — an assistant
// message created after them (ids ascend with time). A message only recorded is not one of
// them. (The assistant's `parentID` is the LAST user message: two messages posted in one
// step have one answer between them.)
func answeredUsers(msgs []sessionMessage) []sessionMessage {
	var lastAssistant string
	for _, m := range msgs {
		if m.Role == "assistant" && m.ID > lastAssistant {
			lastAssistant = m.ID
		}
	}
	var out []sessionMessage
	for _, m := range msgs {
		if m.Role == "user" && lastAssistant > m.ID {
			out = append(out, m)
		}
	}
	return out
}

// settled (pure): nothing is left for the server to do — every user message has a step
// after it and every answer is complete.
func settled(msgs []sessionMessage) bool {
	if len(answeredUsers(msgs)) != countRole(msgs, "user") {
		return false
	}
	for _, m := range msgs {
		if m.Role == "assistant" && !m.Done {
			return false
		}
	}
	return true
}

func countRole(msgs []sessionMessage, role string) int {
	n := 0
	for _, m := range msgs {
		if m.Role == role {
			n++
		}
	}
	return n
}

// enteredLines (pure): the `odea_entered` lines written for the answered user messages
// that carry a hand marker.
func enteredLines(sid string, msgs []sessionMessage) []string {
	var lines []string
	for _, m := range answeredUsers(msgs) {
		if len(turnspine.MarkersIn(m.Text)) == 0 {
			continue
		}
		b, _ := json.Marshal(map[string]any{"type": "odea_entered", "sessionID": sid, "part": map[string]string{"text": m.Text}})
		lines = append(lines, string(b))
	}
	return lines
}

// removeServerFiles: the server file and the password of a turn, once the turn is over.
func removeServerFiles(errs string) {
	if errs == "" {
		return
	}
	serverPath, passwordPath := turnFiles(errs)
	_ = os.Remove(serverPath)
	_ = os.Remove(passwordPath)
	_ = os.Remove(turnClosedPath(serverPath))
}

// turnClosedPath: the marker the helper writes when the run is over — a closed turn takes
// no more message.
func turnClosedPath(serverPath string) string {
	return strings.TrimSuffix(serverPath, ".server") + ".closed"
}

// readServer: the helper's server of a turn and the password of the turn.
func readServer(errs string) (url, pw string, ok bool) {
	serverPath, passwordPath := turnFiles(errs)
	b, err := os.ReadFile(serverPath)
	if err != nil {
		return "", "", false
	}
	var sf serverFile
	if json.Unmarshal(b, &sf) != nil || !strings.HasPrefix(sf.URL, "http://127.0.0.1:") {
		return "", "", false
	}
	p, err := os.ReadFile(passwordPath)
	if err != nil || strings.TrimSpace(string(p)) == "" {
		return "", "", false
	}
	return sf.URL, strings.TrimSpace(string(p)), true
}
