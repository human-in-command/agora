package contract

import (
	"fmt"
	"io"
	"time"

	"agora/connector/internal/pyjson"
)

// Means: by what and with which reliability a held capability is held.
type Means struct {
	Via         string
	Reliability string
}

// AllMeans: optional, the via and the reliability of each held capability.
type AllMeans interface{ AllMeans() map[string]Means }

// Details: optional, a measured precision (without secret) per
// capability.
type Details interface {
	Detail(id string, ctx any) string
}

// WhyNot: optional, the continuation of "n'implémente pas …" per
// capability.
type WhyNot interface{ WhyNot() map[string]string }

// ShimService: what a hook shim event can ask of the machine's service (the
// local socket), without knowing its protocol: talk to it (with a restart if
// it is stopped), or wait for it. Given by `cmd/odea` to `Shim.Run`
// (the hook shim no longer builds the signal by hand for each tool, but it
// keeps the choice of sending it or not, and the formatting of what it
// receives).
type ShimService interface {
	// Send: exchanges `sig` with the service under the command name
	// `commande`; `relancer`: starts the service once if unreachable. nil:
	// service unavailable.
	Send(command string, sig Signal, timeout time.Duration, relaunch bool) map[string]any
	// Unsubscribed: did `odea off` remember an unsubscription for this session
	// key (a hook shim asks the service rather than importing the
	// `delivery` core to read it itself).
	Unsubscribed(key string) bool
	// Log: a line in the machine's log (~/.odea/journal/odea.log)
	// — a hook shim that declares nothing says so ("hook ignoré :
	// <reason>"), even replayed by hand.
	Log(row string)
}

// PermissionService: the hook shim asks the machine's service to declare a
// permission to Odea and wait for its answer, at most `delai`. Returns the
// service's response (`decision`: "autoriser", "refuser" or absent; `motif`;
// `entree_sha256`), nil if it is unavailable. Optional: a service that does
// not offer it relays nothing.
type PermissionService interface {
	RequestPermission(d PermissionRequest, timeout time.Duration) map[string]any
}

// RepositoryChecker: what the connector can say about the repository of a
// conversation for a hook shim (ZCode: the repositories confirmed by the
// user in the Machines view). Injected rather than imported: the ZCode hook
// shim only knows this contract, not `internal/connector`.
type RepositoryChecker interface {
	RepositoryAllowed(tool, repo, cwd string) (allowed, known bool)
}

// SignalFunc: the shape of a hook shim signal the service processes (that of
// `operations.Signal`, taken here without importing `operations` — `contract` is
// below it in the import chain).
type SignalFunc func(signal any, pid int, aPID bool) (*pyjson.Object, error)

// ExtraSignals: optional, the signals the tool itself adds to the
// machine's service (ZCode: "zcode_depot", which its hook shim asks to know
// whether the conversation's repository is allowed) — it replaces the tool
// name hardwired in the core, which now iterates generically over
// `outils.All`. `v`: the connector (RepositoryChecker is enough); `tools`:
// its full registry, for the needs that look at the other tools (ZCode:
// recognize a conversation the connector itself spawned).
type ExtraSignals interface {
	Signals(v RepositoryChecker, tools []Tool) map[string]SignalFunc
}

// Shim: optional, without capability: the tool's hook events (formerly
// `agora-hook`, `agora-hook-zcode`). `Run` reads the hook input (JSON
// on standard input) and the environment of the calling process for the
// given event, acts (it talks to the service itself through `svc` when
// needed — some events, like the refusal of an `odea` write by a sub-agent,
// never talk to the service), and writes on output and error. Always returns
// 0: a hook never blocks the session nor the tool on an Odea error.
//
// It replaces the original declaration (separate `Signal`/`Output`): it
// assumed that every event goes through a uniform socket round trip, which
// is not the case (`avant-outil`, `stop`: local decision, never a socket) —
// replaced here by what the hook shim really does.
type Shim interface {
	Events() []string
	Run(evt string, stdin []byte, environ []string, svc ShimService, output, errs io.Writer) int
}

// ApprovalJudge: optional, what the tool can say about the approval of a
// folder ("trust"): a path → bool function, or nil.
type ApprovalJudge interface {
	ApprovalJudge() func(path string) bool
}

// ProcessSessions: optional, the tool's processes that carry a living
// session on this machine, pid → session key (Claude Code's registry); used
// for identification by ancestry.
type ProcessSessions interface {
	ProcessSessions() map[int]string
}

// ConnectorWakeup: optional, the connector wakes this session itself (a
// ZCode conversation it spawned, restarted by `zcode --resume`): it needs no
// idle watch, and it listens.
type ConnectorWakeup interface {
	WokenByConnector(key string) bool
}

// Forgetter: optional, forgets the readings of sessions that are no longer
// followed (`oublier(gardees)`); the keys: `pid|cle` for Claude, `cle`
// otherwise (see KeptKey, CompositeKey).
type Forgetter interface {
	Forget(kept map[string]bool)
}

// CompositeKey: optional, the key kept by Forget includes the tool's pid
// (Claude Code: one process carries a single session, `pid|cle`; by default,
// without this capability, only the key — a ZCode process carries several
// sessions, the pid does not designate it).
type CompositeKey interface {
	KeyWithPID() bool
}

// KeptKey: the key of a followed session for Forget.
func KeptKey(s *LocalSession, withPID bool) string {
	if withPID {
		return fmt.Sprintf("%d|%s", s.PID, s.Key)
	}
	return s.Key
}
