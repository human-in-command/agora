// The table of Claude Code conversations the connector knows — those it spawned
// (Claude.Start), and those a hook shim linked to it (Refresh, on the
// re-declaration of a served session). It is what makes a conversation wakeable:
// when it dies, the connector can restart it when a message arrives, with
// `claude --resume <key> -p <messages>` (bounded turn; ZCode wakes through its
// live engine). A conversation outside this table (opened on the desktop, driven
// remotely without going through the connector) is never touched: the "process
// not found" refusal concerns it alone.
//
// Mirror of `zcode-lancees.json`: see tools/zcode/launch.go (the
// launchedConversation type and the settings) and conversations.go (persistence).
// Split by responsibility: this file holds the persisted table and the type. See
// link.go (feeding it from a hook shim signal), commands.go (the resume
// command line, pure) and wake.go (the wake-up itself).
package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// Wake-up settings — an exponential backoff (30s → 10m) after failed turns,
// and an ended conversation is forgotten after 7 days.
const (
	launchedFile     = "claude-lancees.json"
	pendingFolder    = "claude-attente" // the messages of a dead conversation
	inProgressFolder = "claude-encours" // the messages carried by the resume turn
	outputsFolder    = "claude-sorties" // the output of the resume turn
	failurePauseMin  = 30 * time.Second
	failurePauseMax  = 10 * time.Minute
	forgetAfter      = 7 * 24 * time.Hour
	resumeHeader     = "Agora messages received while you were idle (reply in their thread):"
)

// nextFailurePause (pure): exponential backoff between failed wake-ups
// (30s → 1m → 2m → 4m → 8m → 10m cap). failures is 1-based.
func nextFailurePause(failures int) time.Duration {
	d := failurePauseMin
	for i := 1; i < failures && d < failurePauseMax; i++ {
		d *= 2
		if d > failurePauseMax {
			return failurePauseMax
		}
	}
	return d
}

// promptMax: a command line argument stays under 128 KiB (Linux); on Windows,
// the whole line holds in 32,767 UTF-16 characters (process_windows.go reduces
// it).
var promptMax = 100 * 1024

// resumeNumber: the resume turns started (unique names).
var resumeNumber atomic.Int64

// launchedConversation: a conversation the connector knows through its own
// table. `PID`/`Start` only speak of the resume turn in progress (0: none) —
// never of the original process, which may be a `--bg` job driven remotely that
// does not concern the connector.
type launchedConversation struct {
	Job        string            `json:"job"`
	Key        string            `json:"key,omitempty"`
	Folder     string            `json:"folder"`
	Binary     string            `json:"binary"`
	Mode       string            `json:"mode,omitempty"`      // the permission mode of the resume turn
	SeenMode   bool              `json:"seen_mode,omitempty"` // the mode is a fact (spawn, attested signal), not the resume default
	Role       string            `json:"role,omitempty"`
	Repository string            `json:"repository,omitempty"` // the repository of the spawn (empty: a directory)
	Env        map[string]string `json:"env,omitempty"`
	PID        int               `json:"pid,omitempty"`
	Start      string            `json:"start,omitempty"`
	Output     string            `json:"output,omitempty"`
	Terminated bool              `json:"terminated,omitempty"`
	LaunchedAt float64           `json:"launched_at"`
	// What it takes to wake as a background session a conversation spawned by Agora
	// (set by Start; for an older entry, re-read from
	// ~/.claude/jobs/<job>/state.json).
	Name          string `json:"name,omitempty"`
	RemoteControl bool   `json:"remote_control,omitempty"`
	Model         string `json:"model,omitempty"`
	Reasoning     string `json:"reasoning,omitempty"` // --effort
	// The isolation regime of the spawn, which the `--bg --resume` wake-up reuses
	// (BgResumeCommand): "aucune" (on the repository), "worktree" (isolated);
	// empty: an entry from before the option, spawned under the former regime
	// (worktree).
	Isolation string `json:"isolation,omitempty"`

	nextTry       time.Time
	wakeFailures  int  // failed wake-ups in a row (for exponential backoff)
	bgFailures    int  // failed background wake-ups in a row
	printFallback bool // two failures: the wake-up falls back to the -p turn
	// Why the last wake-up did not succeed (or did not start), and since when
	// wake-ups have been failing without a break — reported by the polling when it
	// lasts (outage.go).
	wakeReason   string
	failingSince time.Time
	seenSince    time.Time // messages are waiting, seen by this connector since
	turnAt       time.Time // the start of the resume turn in progress
	// (D): the processes (pid → start) that carried the conversation when Agora
	// ended it — never taken for a resume.
	endPIDs map[int]string
}

// recordFailurePause: advances the consecutive wake-up failure counter and sets
// nextTry to the exponential backoff delay (lmu held).
func (r *launchedConversation) recordFailurePause(now time.Time) time.Duration {
	r.wakeFailures++
	pause := nextFailurePause(r.wakeFailures)
	r.nextTry = now.Add(pause)
	return pause
}

// newJob: the identifier of a conversation linked by a hook shim (that of a
// spawn is the `--bg` job returned by the CLI).
func newJob() string {
	return fmt.Sprintf("claude-%d-%d", time.Now().UnixMilli(), resumeNumber.Add(1))
}

func (c *Claude) launchedPath() string { return filepath.Join(c.stateDir, launchedFile) }

func (c *Claude) loadLaunched() {
	c.launchedList = map[string]*launchedConversation{}
	b, err := os.ReadFile(c.launchedPath())
	if err != nil {
		return
	}
	var l []*launchedConversation
	if state.Unmarshal(b, &l) != nil {
		return
	}
	threshold := float64(time.Now().Add(-forgetAfter).Unix())
	for _, r := range l {
		if r == nil || r.Job == "" {
			continue
		}
		if r.Terminated && r.LaunchedAt < threshold {
			c.erase(r.Key) // its waiting messages will no longer go out
			continue
		}
		c.launchedList[r.Job] = r
	}
}

// persist: lmu held.
func (c *Claude) persist() {
	l := make([]*launchedConversation, 0, len(c.launchedList))
	for _, r := range c.launchedList {
		l = append(l, r)
	}
	sort.Slice(l, func(i, j int) bool { return l[i].LaunchedAt < l[j].LaunchedAt })
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return
	}
	_ = machine.WriteAtomic(c.launchedPath(), b, 0o600)
}

// byKey: the known conversation with this key (lmu held).
func (c *Claude) byKey(key string) *launchedConversation {
	if key == "" {
		return nil
	}
	for _, r := range c.launchedList {
		if r.Key == key {
			return r
		}
	}
	return nil
}

func (c *Claude) launchedByKey(key string) *launchedConversation {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	return c.byKey(key)
}

// terminateConversation: the session was ended by Agora (claude stop): the
// conversation leaves the wake-ups, its waiting messages are discarded, and it is
// forgotten after 7 days. Finish has already marked it (markJobEnd) and only
// calls it for a new end.
func (c *Claude) terminateConversation(job string) {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r := c.launchedList[job]
	if r == nil {
		return
	}
	r.Terminated = true
	c.persist()
	key := r.Key
	c.journal("conversation %s ended: no more wake-ups", key)
	c.erase(key)
}

// markJobEnd: the conversation of this job is ended by Agora — marked in the
// table (persisted) even before `claude stop`, which the wake-up re-checks just
// before starting. Returns the cancel function (a failed stop) and whether the
// end is new (not already marked).
func (c *Claude) markJobEnd(job string) (cancel func(), fresh bool) {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r := c.launchedList[job]
	if r == nil {
		return func() {}, true
	}
	if r.Terminated {
		return func() {}, false
	}
	r.Terminated = true
	c.persist()
	return func() {
		c.lmu.Lock()
		defer c.lmu.Unlock()
		r.Terminated = false
		c.persist()
	}, true
}

// finishedBeforeWake: was the conversation ended by Agora since piloter saw it
// alive? Then its current messages are discarded (as effacer does at the end) and
// the wake-up does not happen.
func (c *Claude) finishedBeforeWake(r *launchedConversation, step string) bool {
	if !c.isFinished(r) {
		return false
	}
	_ = os.RemoveAll(c.inProgressFolder(r.Key))
	c.journal("conversation %s ended by Agora during wake-up (%s): no wake-up, messages discarded", r.Key, step)
	return true
}

// stoppableLaunched: is this job a spawn from the connector's table that can
// still be stopped? Otherwise a clear refusal.
func (c *Claude) stoppableLaunched(job string) error {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	r := c.launchedList[job]
	if r == nil {
		return contract.NewRefusal("job %s unknown to connector spawn table: nothing stopped", job)
	}
	if r.Terminated {
		return contract.NewRefusal("job %s already stopped", job)
	}
	return nil
}

// erase: the messages that were waiting for this conversation (lmu held or
// not: best effort).
func (c *Claude) erase(key string) {
	if key == "" {
		return
	}
	_ = os.RemoveAll(c.pendingFolder(key))
	_ = os.RemoveAll(c.inProgressFolder(key))
}

// recordLaunched: the conversation Start has just spawned enters the
// connector's table — the session key is then known (read from `claude agents`),
// without it the conversation cannot be woken.
func (c *Claude) recordLaunched(job, key string, d contract.Launch, binary string) {
	if key == "" {
		return
	}
	c.lmu.Lock()
	defer c.lmu.Unlock()
	if c.byKey(key) != nil {
		return
	}
	r := &launchedConversation{Job: job, Key: key, Folder: d.Folder, Binary: binary, Mode: d.Permission,
		SeenMode: true, Role: d.Role, Repository: d.Repository, Env: d.Env, LaunchedAt: float64(time.Now().Unix()),
		Name: d.Name, RemoteControl: d.RemoteControl, Model: d.Model,
		Reasoning: d.Reasoning, Isolation: d.Isolation}
	if r.Isolation != "worktree" {
		r.Isolation = "aucune"
	}
	c.launchedList[job] = r
	c.persist()
	c.journal("conversation %s spawned (%s): wakeable via claude --resume", key, job)
}

// alive: is the process (pid, start) alive? A missing primitive: no.
func (c *Claude) alive(pid int, start string) bool {
	if pid <= 1 {
		return false
	}
	v, err := c.machine.ProcessAlive(pid, start)
	return err == nil && v
}
