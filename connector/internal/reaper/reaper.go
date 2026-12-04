// Package ramasseur: the children inherited from a previous image of the
// same process.
//
// An update restarts the connector with `syscall.Exec`
// (cmd/agora/relancer_unix.go): same pid, new image. The goroutines that
// were waiting for detached children (sessions, ZCode relays: `go c.Wait()`)
// disappear with the old image; these children, which deliberately survive
// the restart, stay zombies when they exit — nobody waits for them any more
// (24 of them piled up on one server in four days).
//
// At startup, before spawning anything, Collect notes the children already
// there: they can only come from the previous image. Reap waits for them
// one by one, by pid (`wait4(pid, WNOHANG)`), until the last one. Never a
// global wait (`wait(-1)`): it would steal from the `exec.Cmd.Wait` calls of
// the current image the end of their own children.
package reaper

import (
	"fmt"
	"sync"
	"time"
)

// Period: the interval between two rounds of Reap.
var Period = 30 * time.Second

// Heirs: the inherited children still to be reaped.
type Heirs struct {
	mu   sync.Mutex
	pids map[int]bool
	wait func(pid int) bool // true: reaped, or no longer our child
}

// Collect: the children of the current process at this instant. To be called
// at startup, before spawning anything.
func Collect() *Heirs {
	h := &Heirs{pids: map[int]bool{}, wait: waitNonBlocking}
	for _, pid := range children() {
		h.pids[pid] = true
	}
	return h
}

// Remaining: the pids still to be reaped.
func (h *Heirs) Remaining() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]int, 0, len(h.pids))
	for p := range h.pids {
		out = append(out, p)
	}
	return out
}

// Turn: one pass; returns the number of children reaped.
func (h *Heirs) Turn() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for pid := range h.pids {
		if h.wait(pid) {
			delete(h.pids, pid)
			n++
		}
	}
	return n
}

// Reap: one round right away, then one every Period, until the last
// inherited child; `journal` says what is reaped. Returns right away if
// there is nothing.
func (h *Heirs) Reap(journal func(string)) {
	if len(h.Remaining()) == 0 {
		return
	}
	journal(fmt.Sprintf("reaper: %d child(ren) inherited from previous binary, will be reaped on exit %v",
		len(h.Remaining()), h.Remaining()))
	go func() {
		for {
			if n := h.Turn(); n > 0 {
				journal(fmt.Sprintf("reaper: %d inherited child(ren) reaped, %d remaining", n, len(h.Remaining())))
			}
			if len(h.Remaining()) == 0 {
				return
			}
			time.Sleep(Period)
		}
	}()
}
