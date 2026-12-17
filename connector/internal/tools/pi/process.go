package pi

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// -- the turn process -----------------------------------------------------------------------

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
	b   strings.Builder
	max int
}

func (t *boundedBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b.Write(p)
	if t.b.Len() > t.max {
		s := t.b.String()
		t.b.Reset()
		t.b.WriteString(s[len(s)-t.max:])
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
		_ = so.Close()
		return nil, err
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir, c.Env = folder, env
	c.Stdout, c.Stderr = so, se
	t := &turnProcess{cmd: c, outputPath: output, errorsPath: errs, done: make(chan struct{})}
	prepareTree(c)
	if err := c.Start(); err != nil {
		_ = so.Close()
		_ = se.Close()
		_ = os.Remove(output)
		_ = os.Remove(errs)
		return nil, err
	}
	_ = so.Close()
	_ = se.Close()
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

// -- small shared helpers -------------------------------------------------------------------

var reAnsi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)?`)

const frame = "│┃║|╭╮╰╯┌┐└┘╔╗╚╝─━═ \t"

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
		return fmt.Errorf("%w; stderr: %s", err, f)
	}
	return err
}

func readQueue(path string, max int) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := int64(0)
	if max > 0 && st.Size() > int64(max) {
		off = st.Size() - int64(max)
	}
	if _, err := f.Seek(off, 0); err != nil {
		return ""
	}
	b := make([]byte, 0, 1024)
	buf := make([]byte, 32<<10)
	for {
		n, err := f.Read(buf)
		b = append(b, buf[:n]...)
		if err != nil {
			break
		}
	}
	if max > 0 && len(b) > max {
		b = b[len(b)-max:]
	}
	return string(b)
}

