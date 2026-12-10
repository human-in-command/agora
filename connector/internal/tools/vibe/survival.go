package vibe

// Turn survival across connector restarts and re-adoption of in-flight turns.
//
// On Linux, each turn runs in its own systemd scope (machine.OutsideService),
// writing stdout/stderr to files and (on Vibe 3.x) `export.json` + `session/`
// into a per-turn output directory under the connector's state. PID, start time,
// output files, and export directory are persisted so the restarted connector
// can re-adopt the turn and read its result without losing session state.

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

// persistedTurn: a started turn, found again after a connector restart.
type persistedTurn struct {
	PID       int      `json:"pid,omitempty"`
	Start     string   `json:"start,omitempty"`
	Output    string   `json:"output,omitempty"`
	Errors    string   `json:"errors,omitempty"`
	OutputDir string   `json:"output_dir,omitempty"`
	StartedAt string   `json:"started_at,omitempty"`
	Detached  bool     `json:"detached,omitempty"`
	First     bool     `json:"first,omitempty"`
	Messages  []string `json:"messages,omitempty"`
}

type tailOfTurn int

const (
	turnMissing tailOfTurn = iota
	followTurn
	readTurn
)

var errProcessExited = fmt.Errorf("process exited")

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

func (a *Agent) turnBusy(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	if c.turn != nil || c.awaitsFirst {
		return true
	}
	return c.Persisted != nil && a.alive(c.Persisted.PID, c.Persisted.Start)
}

func (a *Agent) wouldBeCut(c *conversation) bool {
	if c == nil || c.Terminated {
		return false
	}
	if a.goos == "linux" && c.Persisted != nil && c.Persisted.Detached {
		return false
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
		out = append(out, "tour vibe "+name)
	}
	sort.Strings(out)
	return out
}

// ResumeTurns: contract.ResumesTurns.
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

func (a *Agent) reapIfChild(c *conversation, pid int) {
	if err := reapChild(pid); err != nil {
		return
	}
	a.concludeTurn(c)
}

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

var outputStillness = time.Minute

func stillOutput(path string) bool {
	if path == "" {
		return true
	}
	st, err := os.Stat(path)
	return err != nil || time.Since(st.ModTime()) >= outputStillness
}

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

func waitQuietOutput(path string) {
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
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

func (a *Agent) concludeTurn(c *conversation) {
	a.mu.Lock()
	ev := c.Persisted
	if ev == nil {
		a.mu.Unlock()
		return
	}
	c.Persisted = nil
	finished := c.Terminated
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
	startedAt, _ := time.Parse(time.RFC3339Nano, ev.StartedAt)
	if ev.First {
		a.renderFirstTurn(c, output, errProcessExited, errs, ev.OutputDir, startedAt)
		a.mu.Lock()
		c.awaitsFirst = false
		a.mu.Unlock()
		if l, ok := a.deliveries.ByKey(c.Key).(*agentDelivery); ok {
			l.restart()
		}
		return
	}
	a.renderPersistedResume(c, ev, output, errs, startedAt)
}

func (a *Agent) renderPersistedResume(c *conversation, ev *persistedTurn, output, errs string, startedAt time.Time) {
	r := a.collectResult(c, output, errs, errProcessExited, ev.OutputDir, startedAt)
	a.noteResult(c, r)
	name := c.Key
	if name == "" {
		name = c.Job
	}
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%v (readopted)", err), errs)
		a.journal("conversation %s: readopted resume turn failed, %d message(s) to retry: %v",
			name, len(ev.Messages), contract.JournalCause(err.Error()))
		if !r.RateLimited() {
			a.TurnFailed(c.Key, false, err.Error())
		}
		return
	}
	a.journal("conversation %s: readopted resume turn completed (%s)", name, a.saidReply(c, r.Text))
	a.acknowledgeMessages(c, ev.Messages)
}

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

func (a *Agent) turnsRoot() string {
	if a.turnsFolder != "" {
		return a.turnsFolder
	}
	return filepath.Join(machine.Expand(state.StateDir()), "vibe-tours")
}

func (a *Agent) outputPaths(unit string) (string, string, error) {
	d := a.turnsRoot()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", "", err
	}
	base := filepath.Join(d, state.Safe(unit))
	return base + ".out", base + ".err", nil
}

// exportDirFor: per-turn `--output-dir` path under the connector's turns folder.
func (a *Agent) exportDirFor(unit string) string {
	if a.launchFile == nil && a.turnsFolder == "" {
		return ""
	}
	d := a.turnsRoot()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return ""
	}
	return filepath.Join(d, state.Safe(unit)+".dir")
}

func (a *Agent) memorize(c *conversation, t currentTurn, detached, first bool, messages []string, outputDir string, startedAt time.Time) {
	ev := &persistedTurn{
		Detached:  detached,
		First:     first,
		Messages:  append([]string(nil), messages...),
		OutputDir: outputDir,
		StartedAt: startedAt.UTC().Format(time.RFC3339Nano),
	}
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

func abandonFiles(t currentTurn, outputDir string) {
	var so, se string
	if e, ok := t.(interface{ Fingerprint() (int, string, string) }); ok {
		_, so, se = e.Fingerprint()
	}
	deleteOutputs(&persistedTurn{Output: so, Errors: se, OutputDir: outputDir})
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
	if ev.OutputDir != "" {
		os.RemoveAll(ev.OutputDir)
	}
}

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

func turnUnitName(c *conversation) string {
	name := c.Job
	if name == "" {
		name = c.Key
	}
	return fmt.Sprintf("agora-vibe-%s-%d", name, time.Now().UnixNano())
}

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)
