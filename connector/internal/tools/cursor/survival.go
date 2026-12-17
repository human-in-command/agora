package cursor

// A cursor-agent turn survives a restart of the connector, then the restarted
// connector re-adopts it.
//
// On Linux, the turn starts in a systemd scope (machine.OutsideService), outside
// the group of odea.service (KillMode=control-group). Its output is a file under
// the connector's state, not a pipe to the parent: the parent can die, the file
// remains. The pid and its start time (field 22 of /proc/<pid>/stat) are
// persisted. At restart, the process is only followed if this pid is still alive
// AND the time is the same — a recycled pid is another process. Otherwise the turn
// is dead: the file is read, without following it.
//
// Windows and macOS do not have this scope. Their turns count in TurnsInFlight:
// mettre-a-jour waits for their end. A Linux turn that could not leave the group
// counts too. A detached turn does not count: the restart can happen, re-adoption
// follows.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// persistedTurn: a started turn, found again after a restart of the connector.
type persistedTurn struct {
	PID      int      `json:"pid,omitempty"`
	Start    string   `json:"start,omitempty"`
	Output   string   `json:"output,omitempty"`
	Errors   string   `json:"errors,omitempty"`
	Detached bool     `json:"detached,omitempty"`
	First    bool     `json:"first,omitempty"`
	Messages []string `json:"messages,omitempty"`
}

// tailOfTurn: what the restarted connector does with a persisted turn.
type tailOfTurn int

const (
	turnMissing tailOfTurn = iota // nothing to take up
	followTurn                    // the same process: we wait for it
	readTurn                      // dead, or recycled pid: we read the file
)

// errProcessExited: the turn was read back from its file, without an exit code
// (the connector that had started it is dead).
var errProcessExited = fmt.Errorf("process exited")

// tailOfTurn says whether the process is followed. It is only followed if it
// is alive and its start time is the one that was persisted. Any other situation:
// the turn is dead, we read what the file contains.
func turnTail(pid int, persistedStart, seenStart string, alive bool) tailOfTurn {
	if pid <= 0 {
		return turnMissing
	}
	if alive && persistedStart != "" && seenStart != "" && persistedStart == seenStart {
		return followTurn
	}
	return readTurn
}

func (a *Agent) tailOf(ev *persistedTurn) tailOfTurn {
	if ev == nil {
		return turnMissing
	}
	alive, start := false, ""
	if a.machine != nil && ev.PID > 0 {
		v, err := a.machine.ProcessAlive(ev.PID, ev.Start)
		alive = err == nil && v
		start, _ = a.machine.ProcessStart(ev.PID)
	}
	return turnTail(ev.PID, ev.Start, start, alive)
}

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

// turnBusy: a turn of this conversation is still running. The pointer in
// memory, the first turn not finished, or a persisted pid that is still the same
// process.
func (a *Agent) turnBusy(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	if c.turn != nil || c.awaitsFirst {
		return true
	}
	return c.Persisted != nil && a.alive(c.Persisted.PID, c.Persisted.Start)
}

// wouldBeCut: a restart of the service would kill this turn. False for a Linux
// turn already out of the group: it survives, and will be re-adopted.
func (a *Agent) wouldBeCut(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	if a.goos == "linux" && c.Persisted != nil && c.Persisted.Detached {
		return false
	}
	return a.turnBusy(c)
}

// TurnsInFlight: contract.TurnsInFlight. Windows and macOS: each turn in progress.
// Linux: only those that have not left the service group.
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
		out = append(out, "tour cursor-agent "+name)
	}
	sort.Strings(out)
	return out
}

// ResumeTurns: contract.ResumesTurns. The turns persisted at startup. A
// process that is still the right one: we follow it. The others: we read their
// file at once, without following them.
func (a *Agent) ResumeTurns() {
	a.mu.Lock()
	var list []*conversation
	for _, c := range a.convs {
		if c != nil && c.Persisted != nil && c.Persisted.PID > 0 && !c.Terminated {
			list = append(list, c)
		}
	}
	a.mu.Unlock()
	for _, c := range list {
		a.resumeOne(c)
	}
}

func (a *Agent) resumeOne(c *conversation) {
	a.mu.Lock()
	ev := c.Persisted
	a.mu.Unlock()
	if ev == nil || ev.PID <= 0 {
		return
	}
	name := c.Job
	if name == "" {
		name = c.Key
	}
	if a.tailOf(ev) == followTurn {
		a.mu.Lock()
		if ev.First && c.Conversation == "" {
			c.awaitsFirst = true
		}
		a.mu.Unlock()
		a.journal("spawn %s: turn readopted (pid %d)", name, ev.PID)
		a.inBackground(func() { a.followToEnd(c) })
		a.inBackground(func() { a.reapIfChild(c, ev.PID) })
		return
	}
	a.journal("spawn %s: turn assumed dead (pid %d), reading output file", name, ev.PID)
	a.concludeTurn(c)
}

// reapIfChild — see reapChild: after a restart with the same pid, the
// re-adopted turn is still the child of the process; reaped, it does not become
// the zombie the probe would take for alive. Not our child (a real restart):
// reapChild returns an error, only the probe follows.
func (a *Agent) reapIfChild(c *conversation, pid int) {
	if err := reapChild(pid); err != nil {
		return
	}
	a.concludeTurn(c)
}

// followToEnd: the re-adopted process, until it is no longer the same.
// Then we read the file.
func (a *Agent) followToEnd(c *conversation) {
	for {
		a.mu.Lock()
		ev := c.Persisted
		finished := c.Terminated
		a.mu.Unlock()
		if ev == nil {
			return
		}
		if finished || a.tailOf(ev) != followTurn {
			a.concludeTurn(c)
			return
		}
		a.waitTail()
	}
}

func (a *Agent) waitTail() {
	d := a.followStep
	if d <= 0 {
		d = time.Second
	}
	time.Sleep(d)
}

// outputStillness: the age beyond which the output of a turn is considered
// still. A grandchild of the turn may still finish writing the result there after
// the leader exits (outputsWait is usually enough for it); the reconciliation
// at reading time waits longer.
var outputStillness = time.Minute

// stillOutput: the output has not moved for outputStillness. An absent file
// does not move.
func stillOutput(path string) bool {
	if path == "" {
		return true
	}
	st, err := os.Stat(path)
	return err != nil || time.Since(st.ModTime()) >= outputStillness
}

// reconcileTurn: when a session is read, a re-adopted turn whose process is no
// longer alive (a zombie is not alive) and whose output no longer moves is wound
// up: read and concluded, the conversation becomes inactive again. Without this,
// an end lost in the middle of a turn — the restart of the connector with the same
// pid during an update — leaves "working" for life. Turns in memory have their own
// wait: nothing to reconcile.
func (a *Agent) reconcileTurn(c *conversation) {
	if c == nil {
		return
	}
	a.mu.Lock()
	ev := c.Persisted
	inMemory := c.turn != nil || c.Terminated
	a.mu.Unlock()
	if ev == nil || inMemory {
		return
	}
	if a.alive(ev.PID, ev.Start) || !stillOutput(ev.Output) {
		return
	}
	name := c.Key
	if name == "" {
		name = c.Job
	}
	a.journal("conversation %s: turn without live process or changing output, considered finished (pid %d)", name, ev.PID)
	a.concludeTurn(c)
}

// waitQuietOutput: the turn's leader has exited, a grandchild may still
// hold the output file and write the end of the result there (waitWriters
// judges from the group; here, for a re-adopted turn, we only have the file). We
// let the output go quiet before reading it — still for half a second, at most
// outputsWait.
func waitQuietOutput(path string) {
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return // absent: nothing to wait for
	}
	size, quiet := int64(-2), 0
	end := time.Now().Add(outputsWait)
	for time.Now().Before(end) && quiet < 5 {
		t := int64(-1)
		if st, err := os.Stat(path); err == nil {
			t = st.Size()
		}
		if t == size {
			quiet++
		} else {
			quiet, size = 0, t
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// concludeTurn: the persisted turn is over (or considered dead). We read the
// file, we attach or acknowledge, then we erase the files.
func (a *Agent) concludeTurn(c *conversation) {
	a.mu.Lock()
	ev := c.Persisted
	if ev == nil {
		a.mu.Unlock()
		return
	}
	c.Persisted = nil
	finished := c.Terminated
	// the end of a concluded turn is visible — without fin_tour, the conversation
	// kept "in turn since" an end frozen at the previous turn.
	if c.turn == nil {
		c.TurnEnd = nowISO()
	}
	a.mu.Unlock()
	a.persist()
	defer deleteOutputs(ev)
	if finished {
		return
	}
	waitQuietOutput(ev.Output)
	output := readQueue(ev.Output, 1<<20)
	errs := readQueue(ev.Errors, 64<<10)
	if ev.First {
		a.renderFirstTurn(c, output, errProcessExited, errs)
		a.mu.Lock()
		c.awaitsFirst = false
		a.mu.Unlock()
		if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
			l.restart()
		}
		return
	}
	a.renderPersistedResume(c, ev, output, errs)
}

// renderPersistedResume: the end of a resume turn read back from its file.
// Success: its messages are to be acknowledged. Failure: they remain to be taken
// up, nothing is acknowledged.
func (a *Agent) renderPersistedResume(c *conversation, ev *persistedTurn, output, errs string) {
	a.noteTokens(c, output)
	_, text, err := readResult(output)
	name := c.Key
	if name == "" {
		name = c.Job
	}
	if err != nil {
		err = withErrors(fmt.Errorf("%v (readopted)", err), errs)
		outOfCredit := a.reportPlanExhausted(err.Error(), output, errs)
		a.journal("conversation %s: readopted resume turn failed, %d message(s) to retry: %v",
			name, len(ev.Messages), contract.JournalCause(err.Error()))
		if contract.ModelGone(err.Error()) {
			a.TurnGaveUp(c.Key, false, err.Error())
		} else if !outOfCredit {
			a.TurnFailed(c.Key, false, err.Error())
		}
		return
	}
	a.noteModel(c, text)
	a.journal("conversation %s: readopted resume turn completed (%s)", name, a.saidReply(c, text))
	a.acknowledgeMessages(c, ev.Messages)
}

// acknowledgeMessages: these identifiers were carried by the turn. The delivery
// acknowledges them; they leave the state.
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
	for _, id := range ids {
		if id == "" || taken[id] {
			continue
		}
		taken[id] = true
		l.entered = append(l.entered, id)
	}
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

// removeAck: the identifier was handed to the deliverer, it leaves the
// state.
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

// commandOutsideGroup: argv in a scope, if the machine knows how.
// detache: the command really changed (systemd-run), the turn will not die with
// the service.
func (a *Agent) commandOutsideGroup(argv []string, unit string) (cmd []string, detached bool) {
	if a.offService == nil || len(argv) == 0 {
		return argv, false
	}
	cmd = a.offService(argv, unit)
	if len(cmd) == 0 || cmd[0] == argv[0] {
		return argv, false
	}
	return cmd, true
}

// launchProcess: the turn, with output files if the connector sets them
// (production). Tests replace demarrer and leave launchFile nil.
func (a *Agent) launchProcess(argv []string, folder string, env []string, unit string) (currentTurn, bool, error) {
	cmd, detached := a.commandOutsideGroup(argv, unit)
	if a.launchFile == nil {
		t, err := a.start(cmd, folder, env)
		return t, detached, err
	}
	so, se, err := a.outputPaths(unit)
	if err != nil {
		return nil, false, err
	}
	t, err := a.launchFile(cmd, folder, env, so, se)
	if err != nil {
		return nil, false, err
	}
	return t, detached, nil
}

func (a *Agent) outputPaths(unit string) (string, string, error) {
	d := a.turnsFolder
	if d == "" {
		d = filepath.Join(machine.Expand(state.StateDir()), "cursor-tours")
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", "", err
	}
	base := filepath.Join(d, state.Safe(unit))
	return base + ".out", base + ".err", nil
}

// memorize: the turn in progress, on the conversation and on disk.
func (a *Agent) memorize(c *conversation, t currentTurn, detached, first bool, messages []string) {
	ev := &persistedTurn{Detached: detached, First: first, Messages: append([]string(nil), messages...)}
	if e, ok := t.(interface{ Fingerprint() (int, string, string) }); ok {
		ev.PID, ev.Output, ev.Errors = e.Fingerprint()
		if ev.PID > 0 && a.machine != nil {
			ev.Start, _ = a.machine.ProcessStart(ev.PID)
		}
	}
	a.mu.Lock()
	c.turn = t
	c.Persisted = ev
	c.TurnSince = nowISO()
	a.mu.Unlock()
	a.persist()
}

// eraseTurn: turn t is over. We remove its persistence and its files, without
// touching a turn started in the meantime.
func (a *Agent) eraseTurn(c *conversation, t currentTurn) {
	a.mu.Lock()
	ev := c.Persisted
	if c.turn == t {
		c.turn = nil
	}
	if ev != nil && sameTurn(t, ev) {
		c.Persisted = nil
	} else {
		ev = nil
	}
	if c.turn == nil && c.Persisted == nil {
		c.TurnEnd = nowISO()
	}
	a.mu.Unlock()
	a.persist()
	deleteOutputs(ev)
}

func sameTurn(t currentTurn, ev *persistedTurn) bool {
	if t == nil || ev == nil {
		return false
	}
	if e, ok := t.(interface{ Fingerprint() (int, string, string) }); ok {
		pid, so, _ := e.Fingerprint()
		return pid == ev.PID && so == ev.Output
	}
	return ev.PID == 0 && ev.Output == ""
}

func abandonFiles(t currentTurn) {
	e, ok := t.(interface{ Fingerprint() (int, string, string) })
	if !ok {
		return
	}
	_, so, se := e.Fingerprint()
	deleteOutputs(&persistedTurn{Output: so, Errors: se})
}

func deleteOutputs(ev *persistedTurn) {
	if ev == nil {
		return
	}
	if ev.Output != "" {
		os.Remove(ev.Output)
	}
	if ev.Errors != "" {
		os.Remove(ev.Errors)
	}
}

// readQueue: the end of the file, at most max bytes (the JSON result is the last
// line). Missing file: "".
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

// turnUnitName: a unique name for the scope and the files of the turn.
func turnUnitName(c *conversation) string {
	name := c.Job
	if name == "" {
		name = c.Key
	}
	return fmt.Sprintf("odea-cursor-%s-%d", name, time.Now().UnixNano())
}

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
