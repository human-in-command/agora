// Event: a minimal clone of `threading.Event` (Python), reused by the
// deliverer and the welcome of the hook shims.
package delivery

import (
	"sync"
	"time"
)

// -- an event (threading.Event) -------------------------------------------

// Event: `threading.Event`.
type Event struct {
	mu     sync.Mutex
	placed bool
	ch     chan struct{}
}

// NewEvent: not set.
func NewEvent() *Event { return &Event{ch: make(chan struct{})} }

// Set sets the event (wakes the waiters).
func (e *Event) Set() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.placed {
		e.placed = true
		close(e.ch)
	}
}

// Clear removes it.
func (e *Event) Clear() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.placed {
		e.placed = false
		e.ch = make(chan struct{})
	}
}

// Is: set?
func (e *Event) Is() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.placed
}

// Wait waits for it to be set, at most d; returns its state.
func (e *Event) Wait(d time.Duration) bool {
	e.mu.Lock()
	if e.placed {
		e.mu.Unlock()
		return true
	}
	ch := e.ch
	e.mu.Unlock()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return e.Is()
	}
}
