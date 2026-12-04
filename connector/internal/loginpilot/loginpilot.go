// Package loginpilote: the login of a tool that shows an address and then
// polls its server until the end (ZCode, Cursor; "nothing to copy back").
// The connector runs the tool's login command on the machine, extracts the
// link from it (https, on a host of the tool), returns it to Agora, then
// waits for the command to exit; the adapter concludes by reading its state
// again. Nothing else from the output leaves the machine (it can carry the
// account's e-mail address, paths): neither log nor server.
//
// Only one login at a time per tool (Guard); the command is killed at the
// deadline or on abort, and waited for: no orphan.
package loginpilot

import (
	"bytes"
	"errors"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
)

var (
	reURL  = regexp.MustCompile(`https://[^\s"'<>\x1b]+`)
	reANSI = regexp.MustCompile(`\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07]*\x07`)
)

// HostAllowed: `h` is one of the hosts, or a subdomain on a dot boundary
// ("z.ai", "zcode.z.ai"; never "faux-z.ai").
func HostAllowed(h string, hosts []string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	for _, a := range hosts {
		if h == a || strings.HasSuffix(h, "."+a) {
			return true
		}
	}
	return false
}

// Link: the first link of the output that is https, without credentials, on
// an allowed host; "" if it is not there (yet).
func Link(output string, hosts []string) string {
	for _, u := range reURL.FindAllString(reANSI.ReplaceAllString(output, ""), -1) {
		p, err := url.Parse(u)
		if err != nil || p.Scheme != "https" || p.User != nil || !HostAllowed(p.Hostname(), hosts) {
			continue
		}
		return u
	}
	return ""
}

// Guard: one login at a time.
type Guard struct {
	mu     sync.Mutex
	active bool
}

func (g *Guard) take() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active {
		return false
	}
	g.active = true
	return true
}

func (g *Guard) release() {
	g.mu.Lock()
	g.active = false
	g.mu.Unlock()
}

// Spec: the login command of a tool.
type Spec struct {
	Name        string   // "zcode login", for errors
	Argv        []string // the command
	Env         []string // nil: the connector's environment
	Hosts       []string // the allowed hosts of the link
	LinkTimeout time.Duration
	Timeout     time.Duration // beyond this, the command is killed
	// Conclude: the outcome, from the output kept on the machine and the
	// success of the command (code 0). Called once, except on abort and
	// timeout. The message is a sentence from the adapter, never the output.
	Conclude func(output string, succeeded bool) contract.LoginOutcome
}

type boundedOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *boundedOutput) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b.Len() < 1<<16 {
		s.b.Write(p)
	}
	return len(p), nil
}

func (s *boundedOutput) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type login struct {
	spec    Spec
	cmd     *exec.Cmd
	output  *boundedOutput
	link    string
	end     chan contract.LoginOutcome
	exited  chan struct{}
	err     error // the result of cmd.Wait, read after sorti
	mu      sync.Mutex
	abandon bool
}

// pipeWait: after the command exits (or dies), the maximum wait for its
// pipes to close (cmd.WaitDelay).
var pipeWait = 5 * time.Second

// ErrBusy: a login of this tool is already running on the machine.
var ErrBusy = errors.New("a login is already in progress on this machine")

// Start: starts the command and returns as soon as the link is known.
func Start(g *Guard, s Spec) (contract.Login, error) {
	if !g.take() {
		return nil, ErrBusy
	}
	cmd := exec.Command(s.Argv[0], s.Argv[1:]...)
	cmd.Env = s.Env
	output := &boundedOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	// A grandchild that keeps the output open (Windows launcher, browser
	// opener) must not block Wait, and so neither tuer() nor the guard.
	cmd.WaitDelay = pipeWait
	if err := cmd.Start(); err != nil {
		g.release()
		return nil, errors.New("\"" + s.Name + "\" failed to start on this machine")
	}
	l := &login{spec: s, cmd: cmd, output: output,
		end: make(chan contract.LoginOutcome, 1), exited: make(chan struct{})}
	go func() {
		l.err = cmd.Wait()
		g.release()
		close(l.exited)
	}()
	limit := time.After(s.LinkTimeout)
	for l.link == "" {
		select {
		case <-l.exited:
			return nil, errors.New("\"" + s.Name + "\" exited without providing a link" + OutputTail(output.String()))
		case <-limit:
			l.kill()
			return nil, errors.New("\"" + s.Name + "\" did not provide a link in time")
		case <-time.After(100 * time.Millisecond):
			l.link = Link(output.String(), s.Hosts)
		}
	}
	go l.follow()
	return l, nil
}

func (l *login) Link() string                         { return l.link }
func (l *login) UserCode() string                     { return "" }
func (l *login) AwaitsCode() bool                     { return false }
func (l *login) Finish() <-chan contract.LoginOutcome { return l.end }

// Paste: nothing to copy back for these tools.
func (l *login) Paste(string) error { return errors.New("this tool does not expect a code") }

// Abandon: contrat.Login.
func (l *login) Abandon() {
	l.mu.Lock()
	l.abandon = true
	l.mu.Unlock()
	l.kill()
}

// kill: stops the command and waits for it.
func (l *login) kill() {
	if l.cmd.Process != nil {
		_ = l.cmd.Process.Kill()
	}
	<-l.exited
}

func (l *login) follow() {
	select {
	case <-l.exited:
	case <-time.After(l.spec.Timeout):
		l.kill()
		l.end <- contract.LoginOutcome{Message: "login did not complete in time on this machine"}
		return
	}
	l.mu.Lock()
	abandon := l.abandon
	l.mu.Unlock()
	if abandon {
		l.end <- contract.LoginOutcome{Message: "login cancelled"}
		return
	}
	l.end <- l.spec.Conclude(l.output.String(), l.err == nil)
}

// OutputTail (pure): the last line the command printed, for the error that
// reports its exit (": <line>"), "" when it printed nothing. Kept short, and
// never a link: an exit without a link is what is being reported.
func OutputTail(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.Contains(l, "://") {
			continue
		}
		if r := []rune(l); len(r) > 300 {
			l = string(r[:300]) + "…"
		}
		return " : " + l
	}
	return ""
}
