package vibe

// Turn survival across connector restarts and re-adoption of in-flight turns
// lives in the shared spine (tools/turnspine); this file keeps the vibe names
// as thin wrappers, plus what is vibe-only (the export directory, the message
// acknowledgements — the delivery queue moves in a later PR).

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/state"
	"agora/connector/internal/tools/turnspine"
)

// The shared types, under the vibe names.
type persistedTurn = turnspine.Persisted
type tailOfTurn = turnspine.Tail

const (
	turnMissing = turnspine.TurnMissing
	followTurn  = turnspine.FollowTurn
	readTurn    = turnspine.ReadTurn
)

var errProcessExited = turnspine.ErrProcessExited

func (a *Agent) tailOf(ev *persistedTurn) tailOfTurn { return turnspine.TailOf(a.machine, ev) }

func (a *Agent) alive(pid int, start string) bool { return turnspine.Alive(a.machine, pid, start) }

func (a *Agent) turnBusy(c *conversation) bool { return turnspine.TurnBusy(a, c) }

func (a *Agent) wouldBeCut(c *conversation) bool { return turnspine.WouldBeCut(a, c) }

// TurnsInFlight: contract.TurnsInFlight.
func (a *Agent) TurnsInFlight() []string { return turnspine.TurnsInFlight(a, "vibe") }

// ResumeTurns: contract.ResumesTurns.
func (a *Agent) ResumeTurns() { turnspine.ResumeTurns(a) }

func (a *Agent) reconcileTurn(c *conversation) { turnspine.ReconcileTurn(a, c) }

func (a *Agent) concludeTurn(c *conversation) { turnspine.ConcludeTurn(a, c) }

func (a *Agent) launchProcess(argv []string, folder string, env []string, unit string) (currentTurn, bool, error) {
	return turnspine.LaunchProcess(a, argv, folder, env, unit)
}

func (a *Agent) turnsRoot() string {
	if a.turnsFolder != "" {
		return a.turnsFolder
	}
	return turnspine.DefaultTurnsRoot("vibe")
}

func (a *Agent) outputPaths(unit string) (string, string, error) {
	return turnspine.OutputPaths(a.turnsRoot(), unit)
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
	turnspine.Memorize(a, c, t, detached, first, messages, outputDir, startedAt)
}

func (a *Agent) eraseTurn(c *conversation, t currentTurn) { turnspine.EraseTurn(a, c, t) }

func abandonFiles(t currentTurn, outputDir string) { turnspine.AbandonFiles(t, outputDir) }

func turnUnitName(c *conversation) string {
	name := c.Job
	if name == "" {
		name = c.Key
	}
	return turnspine.TurnUnitName("vibe", name)
}

// stopPid: the spine's tree kill, under the vibe name.
func stopPid(pid int) error { return turnspine.StopPid(pid) }

// -- message acknowledgements (the delivery queue moves in a later PR) ------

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

var (
	_ contract.TurnsInFlight = (*Agent)(nil)
	_ contract.ResumesTurns  = (*Agent)(nil)
)

// renderPersistedResume: a later turn readopted from disk — fold its result in.
func (a *Agent) renderPersistedResume(c *conversation, ev *persistedTurn, output, errs string, startedAt time.Time) {
	r := a.collectResult(c, output, errs, errProcessExited, ev.OutputDir, startedAt)
	a.noteResult(c, r)
	name := c.Key
	if name == "" {
		name = c.Job
	}
	if err := r.Err(); err != nil {
		a.reportRateLimit(r)
		err = withErrors(fmt.Errorf("%w (readopted)", err), errs)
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

// hideWindow: the spine's window-hiding, under the vibe name.
func hideWindow(c *exec.Cmd) { turnspine.HideWindow(c) }

func turnTail(pid int, persistedStart, seenStart string, alive bool) tailOfTurn {
	return turnspine.TurnTail(pid, persistedStart, seenStart, alive)
}
