package delivery

// The suspension of delivery, which the connector's update sets to drain the
// turns in flight before restarting itself.
//
// Suspend: the stream asks Agora for nothing any more and drops off nothing
// — no new turn starts, messages wait at Agora's (the cursor of a session
// only advances by dropping off: nothing is lost, the pages come back at
// resumption). The turns in flight finish on their own; the update waits for
// them (update.AwaitTurns) then replaces the binary and restarts the
// service, which starts without suspension — nothing is persisted. A failed
// installation must lift the suspension: otherwise the machine would stay
// mute until its next restart.
//
// The suspension carries a deadline — the command that sets it can disappear
// (killed, blocked) between setting and lifting, and the service would stay
// mute indefinitely (this happened once: suspended and never lifted).
// Without an explicit lift after suspensionDeadline, it lifts on its own
// ("suspension expirée" in the log): the service never stays mute by
// accident.

import (
	"fmt"
	"sync"
	"time"
)

// suspensionDeadline: the longest duration of a suspension set by the update
// — 90 s, above the wait for turns (update.MaxTurnsWait, 60 s: a healthy
// install fits under it) and below any incident: the guard only fires for a
// command that disappeared. A variable (not a constant): the tests shorten
// it.
var suspensionDeadline = 90 * time.Second

// guards: the generation of the guard of each deliverer. Suspend → Lift →
// Suspend: the first guard must not lift the second one — each setting
// increments the generation, a guard only lifts the suspension of ITS
// generation. The Deliverer struct lives in served_list.go: this state stays here
// (bounded — a deliverer lives as long as the service, the tests create a
// few dozen).
var guards = struct {
	sync.Mutex
	byDeliverer map[*Deliverer]*counter
}{byDeliverer: map[*Deliverer]*counter{}}

// counter: the current generation of a deliverer (incremented at each
// setting).
type counter struct {
	sync.Mutex
	generation uint64
}

// put: the generation of a new suspension on `l`.
func put(l *Deliverer) (*counter, uint64) {
	guards.Lock()
	c, ok := guards.byDeliverer[l]
	if !ok {
		c = &counter{}
		guards.byDeliverer[l] = c
	}
	guards.Unlock()
	c.Lock()
	defer c.Unlock()
	c.generation++
	return c, c.generation
}

// current: is generation `g` still that of the suspension in place?
func (c *counter) current(g uint64) bool {
	c.Lock()
	defer c.Unlock()
	return c.generation == g
}

// Suspend: no drop-off leaves any more. Idempotent; `raison` is said in
// the log at the setting only. The deadline guard starts with the setting.
func (l *Deliverer) Suspend(reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.suspended {
		return
	}
	l.suspended = true
	l.journal("livraison : suspendue (" + reason + ") ; les messages attendent chez Agora")
	deadline := suspensionDeadline // read here, not in the goroutine
	guard, generation := put(l)
	go l.expireStale(deadline, guard, generation)
}

// expireStale: the deadline guard of a suspension — without an explicit lift at
// the end of its delay, it lifts on its own and the log says so. Lifted in
// the meantime (Lift), or suspension set again (Suspend took over: its
// guard is more recent): the guard stays silent. Service stopped in the
// meantime (Stop, the restart of a successful update): nothing to resume.
func (l *Deliverer) expireStale(d time.Duration, guard *counter, generation uint64) {
	if l.Stop.Wait(d) {
		return
	}
	l.mu.Lock()
	if !l.suspended || !guard.current(generation) {
		l.mu.Unlock()
		return
	}
	l.suspended = false
	l.mu.Unlock()
	l.Wakeup.Set()
	l.journal(fmt.Sprintf("delivery: suspension expired (%s without resume); resuming", d))
}

// Lift: the suspension is lifted, the stream starts again at once (wake-up
// set). Idempotent.
func (l *Deliverer) Lift() {
	l.mu.Lock()
	if !l.suspended {
		l.mu.Unlock()
		return
	}
	l.suspended = false
	l.mu.Unlock()
	l.Wakeup.Set()
	l.journal("livraison : reprise")
}

// Suspended: the state of the suspension.
func (l *Deliverer) Suspended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.suspended
}
