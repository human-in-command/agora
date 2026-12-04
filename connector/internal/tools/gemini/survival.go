package gemini

// Survival of `agy acp` servers across a restart of the connector, then
// re-adoption at the next start.
//
// On Linux, the `agora __relais-gemini` relay starts in a systemd scope
// (machine.OutsideService), outside the service's group. Its pid, start time and
// those of its `agy acp` engine are persisted. At restart, the socket is only
// re-adopted if both processes are still alive with the same start time.
//
// A turn that is not detached (outside a Linux scope) counts in TurnsInFlight:
// `mettre-a-jour` waits for its end before restarting the connector.

import (
	"io"
	"os"
	"sort"

	"agora/connector/internal/contract"
)

func (a *Agent) alive(pid int, start string) bool {
	if a.machine == nil || pid <= 0 {
		return false
	}
	v, err := a.machine.ProcessAlive(pid, start)
	if err != nil || !v {
		return false
	}
	seen, _ := a.machine.ProcessStart(pid)
	return start != "" && seen != "" && start == seen
}

// turnBusy: a turn of this conversation is still running (ACP prompt in flight
// or first turn not finished yet). An `agy acp` server at rest, or running a
// `run_command` background task outside `session/prompt`, is NOT busy: it accepts
// the next `session/prompt` at once.
func (a *Agent) turnBusy(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	return c.inACPTurn || c.awaitsFirst
}

// wouldBeCut: a restart of the service would kill this turn. False for a detached
// ACP relay: it survives and will be re-adopted.
func (a *Agent) wouldBeCut(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	if c.acp != nil {
		return c.inACPTurn && !c.acp.Detached()
	}
	return a.turnBusy(c)
}

// TurnsInFlight: contract.TurnsInFlight.
func (a *Agent) TurnsInFlight() []string {
	a.mu.Lock()
	list := make([]*conversation, 0, len(a.convs))
	for _, c := range a.convs {
		list = append(list, c)
	}
	a.mu.Unlock()
	var out []string
	for _, c := range list {
		if !a.wouldBeCut(c) {
			continue
		}
		name := c.Key
		if name == "" {
			name = c.Job
		}
		out = append(out, "tour gemini "+name)
	}
	sort.Strings(out)
	return out
}

// ResumeTurns: contract.ResumesTurns — re-adopts the `agy acp` servers held by
// relay when the connector starts.
func (a *Agent) ResumeTurns() {
	a.resumeACPRelay()
}

// acknowledgeMessages: these identifiers were carried by a re-adopted prompt. The
// delivery acknowledges them; they leave the state.
func (a *Agent) acknowledgeMessages(c *conversation, ids []string) {
	clean := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return
	}
	a.mu.Lock()
	c.ToAcknowledge = append(c.ToAcknowledge, clean...)
	a.mu.Unlock()
	a.persist()
	if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
		l.resumeAcks()
	}
}

// resumeAcks: the persisted identifiers move into the entries (the
// deliverer's acknowledgement), and leave the queue and the state.
func (l *agentDelivery) resumeAcks() {
	a := l.tool
	a.mu.Lock()
	c := a.convs[l.key]
	if c == nil || len(c.ToAcknowledge) == 0 {
		a.mu.Unlock()
		return
	}
	ids := append([]string(nil), c.ToAcknowledge...)
	c.ToAcknowledge = nil
	a.mu.Unlock()
	a.persist()
	taken := map[string]bool{}
	l.mu.Lock()
	var newList []string
	for _, id := range ids {
		if id == "" || taken[id] {
			continue
		}
		taken[id] = true
		newList = append(newList, id)
	}
	l.addEnteredLocked(newList)
	if len(taken) > 0 {
		rest := l.file[:0]
		for _, e := range l.file {
			if e.id != "" && taken[e.id] {
				continue
			}
			rest = append(rest, e)
		}
		l.file = rest
	}
	l.mu.Unlock()
}

// removeAck: the identifier was handed to the deliverer, it leaves the state.
func (a *Agent) removeAck(key, id string) {
	a.mu.Lock()
	c := a.convs[key]
	if c == nil {
		a.mu.Unlock()
		return
	}
	rest := c.ToAcknowledge[:0]
	for _, x := range c.ToAcknowledge {
		if x != id {
			rest = append(rest, x)
		}
	}
	c.ToAcknowledge = append([]string(nil), rest...)
	a.mu.Unlock()
	a.persist()
}

func (a *Agent) alreadyAcked(key, id string) bool {
	if id == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[key]
	if c == nil {
		return false
	}
	for _, x := range c.ToAcknowledge {
		if x == id {
			return true
		}
	}
	return false
}

// readQueue: the end of the file, at most max bytes. Missing file: "".
func readQueue(path string, max int) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := int64(0)
	if max > 0 && st.Size() > int64(max) {
		off = st.Size() - int64(max)
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil && len(b) == 0 {
		return ""
	}
	return string(b)
}

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
