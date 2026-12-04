package zcode

// The ZCode mailboxes: paths specific to the tool (`delivery` does not know ZCode —
// these paths live here, not as a package variable modifiable from outside).

import (
	"os"
	"path/filepath"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// mailboxesRoot: raw ZCODE_MAILBOX_ROOT (without `~` expanded), otherwise Mailboxes —
// read here only once (there used to be 3 separate reads). `ZCodeMailboxes` expands it
// for a path; `watch.go` needs the raw value, to compare with the literal default
// in the restart command (`restartCommand`).
func mailboxesRoot() string {
	if d := os.Getenv("ZCODE_MAILBOX_ROOT"); d != "" {
		return d
	}
	return Mailboxes
}

// ZCodeMailboxes: ZCODE_MAILBOX_ROOT, otherwise Mailboxes.
func ZCodeMailboxes() string { return machine.Expand(mailboxesRoot()) }

// ZCodeWatchLock: the lock of the idle watch of a ZCode session.
func ZCodeWatchLock(sess string) string {
	return filepath.Join(ZCodeMailboxes(), sess, ".attendre.lock")
}

// stateFolder follows `delivery.StateDir` (the tool no longer imports the core
// for this path, shared with it by convention only — ~/.agora/etat).
func stateFolder() string { return machine.Expand(state.StateDir()) }

// ZCodeWatchFile: the watch command set at welcome (the prompt and end-of-turn
// hook shim re-read it; its absence: not on Agora).
func ZCodeWatchFile(sess string) string {
	return filepath.Join(stateFolder(), "zcode_"+state.Safe(sess)+".veille")
}

// ZCodeDelivererLock follows `livraison.ZCodeDelivererLock` (moved: specific to
// ZCode, not to the core): the lock of the deliverer of a ZCode session.
func ZCodeDelivererLock(sess string) string {
	return filepath.Join(stateFolder(), "zcode_"+state.Safe(sess)+".deliver.lock")
}
