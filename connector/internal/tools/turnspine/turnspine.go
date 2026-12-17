// Package turnspine is the shared spine of the turn-based adapters (vibe, pi):
// the turn process and its bounded output capture, the output files of a
// turn, the process tree, and the survival of turns across connector restarts
// (persisted-turn records, re-adoption scan, re-reading of the output files).
//
// The on-disk state is part of the contract: the persisted-turn record keeps the
// same file names and the same JSON fields for every tool, so a turn started
// by an older connector is re-adopted by the new one, not lost.
//
// The engine is generic over the adapter's conversation record (Conv) and
// driven through the Spine hooks. Each adapter keeps thin wrappers under its
// own names, so its callers and its tests do not change.
package turnspine

import (
	"time"

	"agora/connector/internal/contract"
)

// Turn: a started turn process (replaceable by tests).
type Turn interface {
	Finished() <-chan struct{}
	Result() (string, error)
	Errors() string
	Active() bool
	Stop() error
	// Fingerprint: pid and output files of the process — what the persisted
	// record saves, so a restarted connector finds the turn again. A wrapper
	// that hides it does not compile.
	Fingerprint() (int, string, string)
}

// Conv: the adapter's conversation record, as the spine sees it. The methods
// are called with the adapter's lock held whenever the spine holds it.
type Conv interface {
	SpineKey() string  // the session key (fallback: the job)
	SpineName() string // the job (fallback: the key)
	SpineTerminated() bool
	SpineTurn() Turn
	SetSpineTurn(Turn)
	SpinePersisted() *Persisted
	SetSpinePersisted(*Persisted)
	SpineAwaitsFirst() bool
	SetSpineAwaitsFirst(bool)
	// SpineFirstPending: a readopted first turn must await its result when
	// the tool has no durable session of its own yet.
	SpineFirstPending() bool
	SetSpineTurnSince(string)
	SetSpineTurnEnd(string)
	// The persisted acknowledgements of the messages a turn entered
	// (`to_acknowledge` on disk) — nil-safe: a nil conversation answers nil.
	SpineAcks() []string
	SetSpineAcks([]string)
}

// Spine: the adapter hooks the shared engine drives.
type Spine[C Conv] interface {
	SpineLock()
	SpineUnlock()
	SpineJournal(format string, args ...any)
	SpineInBackground(fn func())
	SpinePersist()
	SpineGoos() string
	SpineMachine() contract.Machine
	SpineFollowStep() time.Duration
	SpineTurnsRoot() string
	SpineOffService() func(cmd []string, unit string) []string
	// SpineWrap: command construction per tool (identity, except an npm
	// `.cmd` launcher, which must go through powershell).
	SpineWrap() func(argv []string, env *[]string) []string
	SpineStart() func(argv []string, folder string, env []string) (Turn, error)
	SpineLaunchFile() func(argv []string, folder string, env []string, output, errs string) (Turn, error)
	SpineConvs() []C // call with the lock held
	SpineNowISO() string
	// SpineRenderFirst: fold the first turn of a spawn readopted from disk.
	SpineRenderFirst(c C, output, errs string, startedAt time.Time, outputDir string)
	// SpineRenderReadopted: fold a later turn readopted from disk.
	SpineRenderReadopted(c C, ev *Persisted, output, errs string, startedAt time.Time)
	SpineRestartDelivery(key string)
	// SpineAfterFirst: the end-of-first-turn hook, called with no lock held,
	// once awaitsFirst is false (the first-done signal ran under the lock).
	SpineAfterFirst(c C)
	// SpineAfterTurn: every turn's end — no lock held, also when the session
	// was terminated during the turn.
	SpineAfterTurn(c C)
}

// Watcher: the optional Spine capability of a turn-based adapter with a watch
// on its started turns (a turn that must not hang forever). Type-asserted at
// the call sites: adapters without a watcher do not implement it.
type Watcher[C Conv] interface {
	SpineWatch(c C, ev *Persisted)
}
