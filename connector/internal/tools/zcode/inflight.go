// The turns in flight, which a connector update waits for before restarting it.
// Only those that WOULD DIE with it.
package zcode

import (
	"sort"
)

// TurnsInFlight: contract.TurnsInFlight. A turn is in flight as long as a sender waits for
// its end in the engine (a watcher set in heldEngine.fins: from just before the
// session/send to the end event, or the death of the engine).
//
// Two exclusions:
//
//   - the turn of a DETACHED engine (held by a relay outside the service group) is
//     not in it: it survives the restart, the resumed connector re-adopts it —
//     waiting for it would be useless (like a cursor-agent turn out of the group);
//   - the turn of an ENDED conversation is not in it either: the engine says nothing
//     about a session closed in mid-flight, and the silent wait counted dead
//     conversations "in flight" forever — observed: a session ended in the evening,
//     still counted an hour and a half later. The watcher is reused at close; this
//     is defense in depth, the table of spawned ones is authoritative.
func (z *ZCode) TurnsInFlight() []string {
	finishedList := map[string]bool{}
	z.lmu.Lock()
	for _, r := range z.launchedList {
		if r.Terminated && r.Key != "" {
			finishedList[r.Key] = true
		}
	}
	z.lmu.Unlock()
	var out []string
	z.holding.mu.Lock()
	engines := make([]*heldEngine, 0, len(z.holding.byFolder))
	for _, mt := range z.holding.byFolder {
		engines = append(engines, mt)
	}
	z.holding.mu.Unlock()
	for _, mt := range engines {
		if mt.detached {
			continue // it survives the restart: the resume will re-adopt it
		}
		mt.mu.Lock()
		for session := range mt.ends {
			if finishedList[session] {
				continue
			}
			out = append(out, "conversation tenue "+session)
		}
		mt.mu.Unlock()
	}
	sort.Strings(out)
	return out
}
