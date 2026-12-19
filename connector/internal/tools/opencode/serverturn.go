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
	drainMax       = 45 * time.Second // what the server still has to do once the run is out
	finalLimit     = 200              // the first window of the final reading (it grows back to the first message handed)
	maxLimit       = 3200             // past it the reading fails
	drainErrors    = 5                // consecutive failed readings before giving up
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

type helperOptions struct {
	bin, serverFile, passwordFile, out string
	// hc and quiet: the client and the pause of the final reading (set by tests only).
	hc    *http.Client
	quiet time.Duration
}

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
		first := true
		for {
			select {
			case s := <-sig:
				if first {
					close(stop)
					first = false
				}
				if c := runCmd.get(); c != nil {
					_ = c.Process.Signal(s) // every signal is passed on, not only the first
				}
			case <-done:
				return
			}
		}
	}()
	defer signal.Stop(sig)

	pw := os.Getenv(passwordEnv)
	var srv *serverProc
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
	// The run's environment holds the password (its own tools inherit it): what it
	// prints, relayed to Odea, has the password replaced.
	stdout, stderr := maskedWriter(os.Stdout, pw), maskedWriter(os.Stderr, pw)
	cmd.Stdout, cmd.Stderr, cmd.Env = stdout, stderr, os.Environ()
	cmd.WaitDelay = turnspine.OutputsWait // a grandchild holding the pipes does not hold the helper
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "opencode relay: run did not start:", err)
		stopServer(srv, o)
		return 1
	}
	runCmd.set(cmd)
	// A signal received between the `stop` test above and this point is not passed to the
	// run: the group kill of a terminate covers it.
	waitErr := cmd.Wait()
	_ = stdout.Close()
	_ = stderr.Close()
	if srv != nil {
		finishServer(o, url, pw, waitErr != nil, stop)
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
func startServer(o helperOptions, pw string, stop <-chan struct{}) (*serverProc, string) {
	cmd := exec.Command(o.bin, serveArgs()...)
	logs := maskedWriter(os.Stderr, pw) // the server's own log never shows the password
	cmd.Stderr, cmd.Env = logs, append(os.Environ(), userEnv+"="+serverUser)
	// Its output goes through a pipe the command itself copies into: Wait returns only
	// once every line has been written (a StdoutPipe read in a goroutine could lose the last).
	out, outW := io.Pipe()
	cmd.Stdout = outW
	cmd.WaitDelay = turnspine.OutputsWait
	if err := cmd.Start(); err != nil {
		_ = outW.Close()
		_ = logs.Close()
		fmt.Fprintln(os.Stderr, "opencode relay: server did not start:", err)
		return nil, ""
	}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			_, _ = io.WriteString(logs, line+"\n")
			if m := listenLine.FindStringSubmatch(line); m != nil {
				select {
				case found <- m[1]:
				default:
				}
			}
		}
	}()
	proc := &serverProc{cmd: cmd, outW: outW, logs: logs}
	fail := func(why string) (*serverProc, string) {
		fmt.Fprintln(os.Stderr, "opencode relay:", why)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		proc.closeOutputs()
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
	return proc, url
}

// serverProc: the server's command and the writers its output goes through.
type serverProc struct {
	cmd  *exec.Cmd
	outW io.Closer
	logs io.Closer
}

// closeOutputs: once the server has exited, its output pipe is closed (the reader of its
// lines ends) and the masker of its log writes what it still holds.
func (s *serverProc) closeOutputs() {
	_ = s.outW.Close()
	_ = s.logs.Close()
}

// ownServer: whether what answers at `url` knows the password of this turn — and
// refuses a request without it. Nothing else is sent to a server before this holds.
func ownServer(hc *http.Client, url, pw string) bool {
	probe := func(auth bool) int {
		req, err := http.NewRequest(http.MethodGet, url+"/session", nil)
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
// A run that failed (a refused quota, an error) leaves nothing to wait for: the
// record is read once.
func finishServer(o helperOptions, url, pw string, runFailed bool, stop <-chan struct{}) {
	if o.serverFile != "" {
		_ = os.WriteFile(turnClosedPath(o.serverFile), []byte("closed"), 0o600)
	}
	// No message was posted to this turn (the connector leaves a trace of the first send,
	// whichever side of the closing it falls): nothing to wait for, nothing to read.
	if !anySend(o.serverFile) {
		appendAnswered(o.out, "", nil)
		return
	}
	hc := o.hc
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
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
	waitSendsLanded(o.serverFile, o.quiet, stop) // posts in flight at the closing land before we look
	failures := 0
	for {
		msgs, err = fetchSince(hc, url, pw, sid, firstSent(o.serverFile))
		if err == nil && (runFailed || settled(msgs)) {
			break
		}
		if err != nil {
			failures++
		} else {
			failures = 0
		}
		if runFailed || errors.Is(err, errTruncated) || failures >= drainErrors || time.Now().After(end) {
			break
		}
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
		}
	}
	if err != nil || (!runFailed && !settled(msgs)) {
		// No complete record (a reading that failed, or the server still busy when the wait
		// ran out): the connector decides nothing from it — the hands stay held, neither
		// acknowledged nor given back (the model may have received them).
		return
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
func stopServer(srv *serverProc, o helperOptions) {
	if srv != nil {
		_ = srv.cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = srv.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(serverStopWait):
			_ = srv.cmd.Process.Kill()
			<-done
		}
		srv.closeOutputs()
	}
	if o.serverFile != "" {
		_ = os.Remove(o.serverFile)
		_ = os.Remove(turnClosedPath(o.serverFile))
		removeSendMarkers(o.serverFile)
	}
	if o.passwordFile != "" {
		_ = os.Remove(o.passwordFile)
	}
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
	removeSendMarkers(serverPath)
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
