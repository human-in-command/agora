package turnspine

// Core: the agent core of a turn-based adapter, EMBEDDED by each adapter's
// Agent (pi, dsh). It holds the shared fields — lock, maps, number, machine,
// configuration, folders, declare / trust / checked / onPlan, the queue
// registry, the turn reporter, the launch plumbing, the journal — and
// implements the Spine and queue hooks over them. What differs per tool
// stays as the four hook fields.

import (
	"fmt"
	"regexp"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/deliveries"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// Core: the shared agent core, embedded by an adapter's Agent.
type Core[C BaseConv] struct {
	contract.TurnReporter

	Tool   string
	KeyRe  *regexp.Regexp
	Mu     sync.Mutex
	Convs  map[string]C
	ByJob  map[string]C
	Number int

	Machine     contract.Machine
	Conf        *pyjson.Object
	Goos        string
	Home        string
	TurnsFolder string
	FileState   string
	FollowStep  time.Duration
	Discarded   []string // env prefixes dropped from every turn

	Declare func(contract.Signal) (contract.Declared, error)
	Trust   func(folder string) bool
	Checked func(repo string) bool

	AccountProvider string
	OnPlan          func(provider, window string, resumed time.Time, detail string)
	Queues          deliveries.Deliveries
	Jobs            sync.WaitGroup
	Journal         func(string)

	Candidates func() []string
	GitRoot    func(string) string
	WorkRoot   func(string) string
	Start      func(argv []string, folder string, env []string) (Turn, error)
	LaunchFile func(argv []string, folder string, env []string, output, errs string) (Turn, error)
	OffService func(cmd []string, unit string) []string
	Wrap       func(argv []string, env *[]string) []string

	// The tool's own hooks (the only ones that differ).
	NewConv      func(job, root string, l contract.Launch, model, thinking string) C
	CollectFacts func(c C, output, errs string) Facts
	Resumable    func(c C) bool
	PrepareTurn  func(key string, batch []Entry) (TurnPrep[C], int, bool)

	// Declared options, nil by default: a watcher on a started turn (the
	// watcher itself lives in the adapter), a retry of a transient first
	// turn (a cold endpoint warming up), a custom quota window for the
	// report, and the clock's wait (tests replace it).
	Watch       func(c C, ev *Persisted)
	Settling    func(c C, ev *Persisted) // told which persisted turn a readopted fold is about to count (no lock held)
	FirstRetry  func(c C, output, errs string, attempt int, startedAt time.Time) time.Duration
	QuotaReport func(c C, f Facts) (provider, window string, resumed time.Time, detail string, ok bool)
	Sleep       func(time.Duration)
	AfterFirst  func(c C) // once the first turn is folded in (no lock held)
	AfterTurn   func(c C) // after every turn is folded in (no lock held)
}

// NewCore: a core with the maps and standard plumbing wired.
func NewCore[C BaseConv](tool string, m contract.Machine, conf *pyjson.Object, journal func(string)) Core[C] {
	if conf == nil {
		conf = pyjson.New()
	}
	goos := ""
	if m != nil {
		goos = m.Name()
	}
	return Core[C]{
		Tool: tool, Machine: m, Conf: conf, Journal: journal, Goos: goos,
		Convs: map[string]C{}, ByJob: map[string]C{},
		GitRoot: machine.GitRoot, WorkRoot: machine.WorkRoot,
		Start: Start, LaunchFile: StartOnFiles, OffService: machine.OutsideService,
		FollowStep: time.Second, Sleep: time.Sleep,
	}
}

func (c *Core[C]) SpineLock()   { c.Mu.Lock() }
func (c *Core[C]) SpineUnlock() { c.Mu.Unlock() }

func (c *Core[C]) SpineJournal(f string, x ...any) {
	if c.Journal != nil {
		c.Journal(c.Tool + " : " + fmt.Sprintf(f, x...))
	}
}

func (c *Core[C]) SpineInBackground(fn func()) {
	c.Jobs.Add(1)
	go func() {
		defer c.Jobs.Done()
		fn()
	}()
}

func (c *Core[C]) SpinePersist()                  { Persist(c) }
func (c *Core[C]) SpineGoos() string              { return c.Goos }
func (c *Core[C]) SpineMachine() contract.Machine { return c.Machine }
func (c *Core[C]) SpineFollowStep() time.Duration { return c.FollowStep }

func (c *Core[C]) SpineTurnsRoot() string {
	if c.TurnsFolder != "" {
		return c.TurnsFolder
	}
	return DefaultTurnsRoot(c.Tool)
}

func (c *Core[C]) SpineOffService() func(cmd []string, unit string) []string { return c.OffService }
func (c *Core[C]) SpineWrap() func(argv []string, env *[]string) []string    { return c.Wrap }

func (c *Core[C]) SpineStart() func(argv []string, folder string, env []string) (Turn, error) {
	return c.Start
}

func (c *Core[C]) SpineLaunchFile() func(argv []string, folder string, env []string, output, errs string) (Turn, error) {
	return c.LaunchFile
}

// SpineConvs: call with the lock held.
func (c *Core[C]) SpineConvs() []C { return Convs(c.Convs) }

func (c *Core[C]) SpineNowISO() string { return NowISO() }

// SpineRenderFirst: the first turn readopted from disk.
func (c *Core[C]) SpineRenderFirst(cv C, output, errs string, startedAt time.Time, _ string) {
	RenderFirstTurn(c, cv, output, ErrProcessExited, errs, startedAt)
}

// SpineRenderReadopted: a later turn readopted from disk.
func (c *Core[C]) SpineRenderReadopted(cv C, ev *Persisted, output, errs string, startedAt time.Time) {
	RenderReadopted(c, cv, ev, output, errs, startedAt)
}

func (c *Core[C]) SpineRestartDelivery(key string) {
	if q, ok := c.Queues.ByKey(key).(*Queue[C]); ok {
		q.Restart()
	}
}

// SpineAfterFirst: the end-of-first-turn hook — no lock held (it may touch
// files). The first-done signal is bookkeeping, not a hook: the call sites run
// it under the lock, then unlock, then call this.
func (c *Core[C]) SpineAfterFirst(cv C) {
	if c.AfterFirst != nil {
		c.AfterFirst(cv)
	}
}

// SpineAfterTurn: every turn's end — no lock held.
func (c *Core[C]) SpineAfterTurn(cv C) {
	if c.AfterTurn != nil {
		c.AfterTurn(cv)
	}
}

// SpineSettling: the adapter's bookkeeping before a persisted turn is folded in,
// when it declared one.
func (c *Core[C]) SpineSettling(cv C, ev *Persisted) {
	c.Mu.Lock()
	f := c.Settling
	c.Mu.Unlock()
	if f != nil {
		f(cv, ev)
	}
}

// SpineWatch: the adapter's watcher, when it declared one.
func (c *Core[C]) SpineWatch(cv C, ev *Persisted) {
	c.Mu.Lock()
	w := c.Watch
	c.Mu.Unlock()
	if w != nil {
		w(cv, ev)
	}
}

// ConvFor: call with the lock held. A missing key answers a fresh empty
// record — never a nil one, promoted methods would panic on a typed nil.
func (c *Core[C]) ConvFor(key string) C {
	if cv, ok := c.Convs[key]; ok {
		return cv
	}
	return c.NewConv(key, "", contract.Launch{}, "", "")
}

func (c *Core[C]) Deliveries() *deliveries.Deliveries { return &c.Queues }

func (c *Core[C]) Pulse(key string) (bool, string, bool) { return Pulse(c, key) }

// FitBatch: the shared prompt-size batching over the queue's entries.
func (c *Core[C]) FitBatch(file []Entry) ([]Entry, []Entry, string) {
	return BatchThatFits(file, BatchBudget(c.Goos), c.Goos)
}

// RunBatch: one batch as one turn (the shared skeleton).
func (c *Core[C]) RunBatch(key string, batch []Entry) BatchResult { return RunBatch(c, key, batch) }

// TurnsInFlight: contract.TurnsInFlight.
func (c *Core[C]) TurnsInFlight() []string { return TurnsInFlight(c, c.Tool) }

// ResumeTurns: contract.ResumesTurns.
func (c *Core[C]) ResumeTurns() { ResumeTurns(c) }

func (c *Core[C]) Load()       { Load(c) }
func (c *Core[C]) Persist()    { Persist(c) }
func (c *Core[C]) Retain(cv C) { Retain(c, cv) }
