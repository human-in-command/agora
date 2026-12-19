package opencode

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"sync"
)

// The server is read once per new step of the run, never at a fixed rhythm: a message
// handed to the turn can only enter at a new step, and the run's own stream announces
// each one (`step_start`). The stream is followed by offset (only its new bytes are read),
// and what the last reading showed is kept until the next step.
var stepStartRe = regexp.MustCompile(`"type"\s*:\s*"step_start"`)

// stepRead: the state of those readings for one turn (its error file identifies it).
type stepRead struct {
	mu     sync.Mutex
	errs   string
	off    int64
	steps  int // step_start lines seen in the stream
	readAt int // the number of steps when the server was last read
	have   bool
	msgs   []sessionMessage
}

// advance: the steps seen in `out` so far (only whole lines count).
func (s *stepRead) advance(out string) int {
	f, err := os.Open(out)
	if err != nil {
		return s.steps
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err == nil && st.Size() < s.off {
		s.off, s.steps, s.have = 0, 0, false // the stream was replaced: start again
	}
	if _, err := f.Seek(s.off, io.SeekStart); err != nil {
		return s.steps
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return s.steps
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	s.steps += len(stepStartRe.FindAll(b[:end], -1))
	s.off += int64(end)
	return s.steps
}

// read: the messages — from the cache while no new step started, from `fetch` otherwise.
func (s *stepRead) read(out string, fetch func() ([]sessionMessage, error)) ([]sessionMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.advance(out)
	if s.have && n == s.readAt {
		return s.msgs, true
	}
	msgs, err := fetch()
	if err != nil {
		return nil, false
	}
	s.msgs, s.readAt, s.have = msgs, n, true
	return msgs, true
}

// readsFor: the step reader of a conversation's turn (a new turn, a new reader).
func (a *Agent) readsFor(key, errs string) *stepRead {
	a.smu.Lock()
	defer a.smu.Unlock()
	if a.reads == nil {
		a.reads = map[string]*stepRead{}
	}
	r := a.reads[key]
	if r == nil || r.errs != errs {
		r = &stepRead{errs: errs}
		a.reads[key] = r
	}
	return r
}
