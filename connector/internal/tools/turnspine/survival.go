package turnspine

// Turn survival across connector restarts and re-adoption of in-flight
// turns.
//
// On Linux, each turn runs in its own systemd scope (machine.OutsideService),
// writing stdout/stderr to files under the connector's state (and, for tools
// that export, an extra per-turn output directory). PID, start time and output
// files are persisted, so the restarted connector re-adopts a still-running
// turn and reads its result without losing anything.
//
// The persisted record is on-disk state: same file names, same JSON fields for
// every tool — a turn started by an older connector is re-adopted by the new
// one.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// Persisted: a started turn, found again after a connector restart.
type Persisted struct {
	PID        int      `json:"pid,omitempty"`
	Start      string   `json:"start,omitempty"`
	Output     string   `json:"output,omitempty"`
	Errors     string   `json:"errors,omitempty"`
	OutputDir  string   `json:"output_dir,omitempty"`
	PromptFile string   `json:"prompt_file,omitempty"` // the turn's prompt file, deleted with the outputs
	StartedAt  string   `json:"started_at,omitempty"`
	Socket     string   `json:"socket,omitempty"` // a relay's socket: the turn's input channel, plugged again after a restart
	Detached   bool     `json:"detached,omitempty"`
	First      bool     `json:"first,omitempty"`
	Messages   []string `json:"messages,omitempty"`
	// Steered: messages handed to the running turn (hand → Odea message ids) and not yet
	// seen entering; kept so a restarted connector never hands them over again.
	Steered map[string][]string `json:"steered,omitempty"`
}

// Tail: what the persisted record of a turn says at connector startup.
type Tail int

const (
	// TurnMissing: no persisted turn.
	TurnMissing Tail = iota
	// FollowTurn: the process is still alive — follow it to its end.
	FollowTurn
	// ReadTurn: the process is gone — read its output files.
	ReadTurn
)

// ErrProcessExited: the turn's process is gone; its result is in the files.
var ErrProcessExited = fmt.Errorf("process exited")

// TurnTail (pure): the tail class of a persisted record.
func TurnTail(pid int, persistedStart, seenStart string, alive bool) Tail {
	if pid <= 0 {
		return TurnMissing
	}
	if alive && persistedStart != "" && seenStart != "" && persistedStart == seenStart {
		return FollowTurn
	}
	return ReadTurn
}

// TailOf: the tail class of a persisted record, against the live process.
func TailOf(m interface {
	ProcessAlive(pid int, start string) (bool, error)
	ProcessStart(pid int) (string, error)
}, ev *Persisted) Tail {
	if ev == nil {
		return TurnMissing
	}
	alive, start := false, ""
	if m != nil && ev.PID > 0 {
		v, err := m.ProcessAlive(ev.PID, ev.Start)
		alive = err == nil && v
		start, _ = m.ProcessStart(ev.PID)
	}
	return TurnTail(ev.PID, ev.Start, start, alive)
}

// Alive: whether pid is the process that was persisted (start time matches).
func Alive(m interface {
	ProcessAlive(pid int, start string) (bool, error)
	ProcessStart(pid int) (string, error)
}, pid int, start string) bool {
	if m == nil || pid <= 0 {
		return false
	}
	v, err := m.ProcessAlive(pid, start)
	if err != nil || !v {
		return false
	}
	seen, _ := m.ProcessStart(pid)
	return start != "" && seen != "" && start == seen
}

// TurnBusy: the conversation has a turn in flight.
// The Conv methods are nil-safe (a nil conversation answers zero values), so
// no nil guard is needed here — `any(c) == nil` would not catch a typed nil.
func TurnBusy[C Conv](s Spine[C], c C) bool {
	if c.SpineTerminated() {
		return false
	}
	if c.SpineTurn() != nil || c.SpineAwaitsFirst() {
		return true
	}
	return c.SpinePersisted() != nil && Alive(s.SpineMachine(), c.SpinePersisted().PID, c.SpinePersisted().Start)
}

// WouldBeCut: the turn would not survive a connector restart.
func WouldBeCut[C Conv](s Spine[C], c C) bool {
	if c.SpineTerminated() {
		return false
	}
	if s.SpineGoos() == "linux" && c.SpinePersisted() != nil && c.SpinePersisted().Detached {
		return false
	}
	return TurnBusy(s, c)
}

// TurnsInFlight: the names of the turns that would be cut by a restart.
func TurnsInFlight[C Conv](s Spine[C], tool string) []string {
	s.SpineLock()
	list := s.SpineConvs()
	s.SpineUnlock()
	var out []string
	for _, c := range list {
		if !WouldBeCut(s, c) {
			continue
		}
		name := c.SpineKey()
		out = append(out, "tour "+tool+" "+name)
	}
	sort.Strings(out)
	return out
}

// ResumeTurns: at the connector's startup, take back the turns that
// survived it.
func ResumeTurns[C Conv](s Spine[C]) {
	s.SpineLock()
	var list []C
	for _, c := range s.SpineConvs() {
		if c.SpinePersisted() != nil && c.SpinePersisted().PID > 0 && !c.SpineTerminated() {
			list = append(list, c)
		}
	}
	s.SpineUnlock()
	for _, c := range list {
		ResumeOne(s, c)
	}
}

// ResumeOne: re-adopt one persisted turn.
func ResumeOne[C Conv](s Spine[C], c C) {
	s.SpineLock()
	ev := c.SpinePersisted()
	s.SpineUnlock()
	if ev == nil || ev.PID <= 0 {
		return
	}
	name := c.SpineName()
	if TailOf(s.SpineMachine(), ev) == FollowTurn {
		s.SpineLock()
		if ev.First && c.SpineFirstPending() {
			c.SetSpineAwaitsFirst(true)
		}
		s.SpineUnlock()
		s.SpineJournal("spawn %s: turn readopted (pid %d)", name, ev.PID)
		if w, ok := any(s).(Watcher[C]); ok {
			w.SpineWatch(c, ev)
		}
		s.SpineInBackground(func() { FollowToEnd(s, c) })
		s.SpineInBackground(func() { ReapIfChild(s, c, ev.PID) })
		return
	}
	s.SpineJournal("spawn %s: turn assumed dead (pid %d), reading output file", name, ev.PID)
	ConcludeTurn(s, c)
}

// ReapIfChild: reap the turn's child if it is ours, then conclude the turn.
func ReapIfChild[C Conv](s Spine[C], c C, pid int) {
	if err := ReapChild(pid); err != nil {
		return
	}
	ConcludeTurn(s, c)
}

// FollowToEnd: follow a readopted turn until its process is gone.
func FollowToEnd[C Conv](s Spine[C], c C) {
	for {
		s.SpineLock()
		ev := c.SpinePersisted()
		finished := c.SpineTerminated()
		s.SpineUnlock()
		if ev == nil {
			return
		}
		if finished || TailOf(s.SpineMachine(), ev) != FollowTurn {
			ConcludeTurn(s, c)
			return
		}
		WaitTail(s)
	}
}

// WaitTail: the poll interval between two looks at a readopted turn.
func WaitTail[C Conv](s Spine[C]) {
	d := s.SpineFollowStep()
	if d <= 0 {
		d = time.Second
	}
	time.Sleep(d)
}

// OutputStillness: an output file untouched for this long is finished.
var OutputStillness = time.Minute

// StillOutput (pure): whether an output file has been still for long enough.
func StillOutput(path string) bool {
	if path == "" {
		return true
	}
	st, err := os.Stat(path)
	return err != nil || time.Since(st.ModTime()) >= OutputStillness
}

// ReconcileTurn: a persisted turn with neither a live process nor a changing
// output is finished — read it.
func ReconcileTurn[C Conv](s Spine[C], c C) {
	s.SpineLock()
	ev := c.SpinePersisted()
	inMemory := c.SpineTurn() != nil || c.SpineTerminated()
	s.SpineUnlock()
	if ev == nil || inMemory {
		return
	}
	if Alive(s.SpineMachine(), ev.PID, ev.Start) || !StillOutput(ev.Output) {
		return
	}
	s.SpineJournal("conversation %s: turn without live process or changing output, considered finished (pid %d)",
		c.SpineKey(), ev.PID)
	ConcludeTurn(s, c)
}

// WaitQuietOutput: wait until an output file stops growing.
func WaitQuietOutput(path string) {
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	size, quiet := int64(-2), 0
	end := time.Now().Add(OutputsWait)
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

// TurnSettling: optional, the adapter told which persisted turn is folded in next
// (its record is already cleared when the fold runs).
type TurnSettling[C Conv] interface{ SpineSettling(c C, ev *Persisted) }

// ConcludeTurn: a persisted turn is over — read its output files, fold the
// result in through the adapter's hooks, delete the files.
func ConcludeTurn[C Conv](s Spine[C], c C) {
	s.SpineLock()
	ev := c.SpinePersisted()
	if ev == nil {
		s.SpineUnlock()
		return
	}
	c.SetSpinePersisted(nil)
	finished := c.SpineTerminated()
	if c.SpineTurn() == nil {
		c.SetSpineTurnEnd(s.SpineNowISO())
	}
	s.SpineUnlock()
	s.SpinePersist()
	defer DeleteOutputs(ev)
	if !finished {
		if k, ok := any(s).(TurnSettling[C]); ok {
			k.SpineSettling(c, ev) // the turn about to be folded in, for the adapter's own bookkeeping
		}
		WaitQuietOutput(ev.Output)
		output := ReadQueue(ev.Output, 1<<20)
		errs := ReadQueue(ev.Errors, 64<<10)
		startedAt, _ := time.Parse(time.RFC3339Nano, ev.StartedAt)
		if ev.First {
			s.SpineRenderFirst(c, output, errs, startedAt, ev.OutputDir)
		} else {
			s.SpineRenderReadopted(c, ev, output, errs, startedAt) // ends with SpineAfterTurn
		}
	}
	if ev.First {
		// same order as FollowFirstTurn: no lock held around the hooks
		s.SpineLock()
		c.SetSpineAwaitsFirst(false)
		if bc, ok := any(c).(BaseConv); ok {
			bc.SignalFirstDone() // bookkeeping: under the lock
		}
		s.SpineUnlock()
		s.SpineAfterFirst(c) // the hook alone, no lock held
		s.SpineRestartDelivery(c.SpineKey())
		s.SpineAfterTurn(c) // every turn's end, also a first turn taken back after a restart
	} else if finished {
		s.SpineAfterTurn(c) // terminated meanwhile: no render, still the turn's end
	}
}

// CommandOutsideGroup: wraps the command in the machine's outside service
// (systemd scope on Linux) when there is one.
func CommandOutsideGroup(offService func(cmd []string, unit string) []string, argv []string, unit string) (cmd []string, detached bool) {
	if offService == nil || len(argv) == 0 {
		return argv, false
	}
	cmd = offService(argv, unit)
	if len(cmd) == 0 || cmd[0] == argv[0] {
		return argv, false
	}
	return cmd, true
}

// LaunchProcess: starts a turn, detached in its own scope on Linux when
// possible, with its output on files so a restarted connector reads it again.
func LaunchProcess[C Conv](s Spine[C], argv []string, folder string, env []string, unit string) (Turn, bool, error) {
	argv = s.SpineWrap()(argv, &env)
	cmd, detached := CommandOutsideGroup(s.SpineOffService(), argv, unit)
	if s.SpineLaunchFile() == nil {
		t, err := s.SpineStart()(cmd, folder, env)
		return t, detached, err
	}
	so, se, err := OutputPaths(s.SpineTurnsRoot(), unit)
	if err != nil {
		return nil, false, err
	}
	t, err := s.SpineLaunchFile()(cmd, folder, env, so, se)
	if err != nil {
		return nil, false, err
	}
	return t, detached, nil
}

// DefaultTurnsRoot: <state>/<tool>-tours when the adapter sets none.
func DefaultTurnsRoot(tool string) string {
	return filepath.Join(machine.Expand(state.StateDir()), tool+"-tours")
}

// OutputPaths: the output/error file paths of a turn unit under turnsRoot.
func OutputPaths(turnsRoot, unit string) (string, string, error) {
	if err := os.MkdirAll(turnsRoot, 0o700); err != nil {
		return "", "", err
	}
	base := filepath.Join(turnsRoot, state.Safe(unit))
	return base + ".out", base + ".err", nil
}

// Memorize: persist a started turn on the conversation.
func Memorize[C Conv](s Spine[C], c C, t Turn, detached, first bool, messages []string, outputDir, promptFile string, startedAt time.Time) {
	ev := &Persisted{
		Detached:   detached,
		First:      first,
		Messages:   append([]string(nil), messages...),
		OutputDir:  outputDir,
		PromptFile: promptFile,
		StartedAt:  startedAt.UTC().Format(time.RFC3339Nano),
	}
	ev.PID, ev.Output, ev.Errors = t.Fingerprint()
	if ev.PID > 0 && s.SpineMachine() != nil {
		ev.Start, _ = s.SpineMachine().ProcessStart(ev.PID)
	}
	s.SpineLock()
	c.SetSpineTurn(t)
	c.SetSpinePersisted(ev)
	c.SetSpineTurnSince(s.SpineNowISO())
	s.SpineUnlock()
	s.SpinePersist()
	if w, ok := any(s).(Watcher[C]); ok {
		w.SpineWatch(c, ev)
	}
}

// EraseTurn: the in-memory turn is over — drop it and its persisted record.
func EraseTurn[C Conv](s Spine[C], c C, t Turn) {
	s.SpineLock()
	ev := c.SpinePersisted()
	if c.SpineTurn() == t {
		c.SetSpineTurn(nil)
	}
	if ev != nil && SameTurn(t, ev) {
		c.SetSpinePersisted(nil)
	} else {
		ev = nil
	}
	if c.SpineTurn() == nil && c.SpinePersisted() == nil {
		c.SetSpineTurnEnd(s.SpineNowISO())
	}
	s.SpineUnlock()
	s.SpinePersist()
	DeleteOutputs(ev)
}

// SameTurn (pure): whether the in-memory turn is the persisted one.
func SameTurn(t Turn, ev *Persisted) bool {
	if t == nil || ev == nil {
		return false
	}
	pid, so, _ := t.Fingerprint()
	return pid == ev.PID && so == ev.Output
}

// AbandonFiles: delete the output files of an abandoned turn.
func AbandonFiles(t Turn, outputDir string) {
	_, so, se := t.Fingerprint()
	DeleteOutputs(&Persisted{Output: so, Errors: se, OutputDir: outputDir})
}

// DeleteOutputs: delete the output files of a persisted turn.
func DeleteOutputs(ev *Persisted) {
	if ev == nil {
		return
	}
	if ev.Output != "" {
		_ = os.Remove(ev.Output)
	}
	if ev.Errors != "" {
		_ = os.Remove(ev.Errors)
	}
	if ev.OutputDir != "" {
		_ = os.RemoveAll(ev.OutputDir)
	}
	if ev.PromptFile != "" {
		_ = os.Remove(ev.PromptFile)
	}
}

// TurnUnitName: the unique unit name of a turn (scope, output files).
func TurnUnitName(tool, name string) string {
	return fmt.Sprintf("odea-%s-%s-%d", tool, name, time.Now().UnixNano())
}
