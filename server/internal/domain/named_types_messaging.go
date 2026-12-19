package domain

// Closed lists of the messaging objects. Each type owns its values here; the
// constants stay untyped so the layers that still carry a plain string compile
// while they are moved to the type one layer at a time. A value read from the
// database converts with X(s) and is never rejected: Valid is for input only.

// ThreadState is the lifecycle state of a thread (threads.state).
type ThreadState string

// AllThreadStates returns every thread state.
func AllThreadStates() []ThreadState {
	return []ThreadState{ThreadStateOpen, ThreadStateClosed, ThreadStateArchived}
}

// Valid reports whether s is one of the closed list.
func (s ThreadState) Valid() bool { return inList(s, AllThreadStates()) }

// ThreadAccess is the access policy of a thread (threads.access).
type ThreadAccess string

// AllThreadAccesses returns every thread access policy.
func AllThreadAccesses() []ThreadAccess {
	return []ThreadAccess{ThreadAccessFree, ThreadAccessInvitation}
}

// Valid reports whether a is one of the closed list.
func (a ThreadAccess) Valid() bool { return inList(a, AllThreadAccesses()) }

// WakeMode is how a session is woken for a message: the connector pushes it, or
// the session polls on its own schedule.
type WakeMode string

// Wake modes.
const (
	WakeModePush = "push"
	WakeModePoll = "poll"
)

// AllWakeModes returns every wake mode.
func AllWakeModes() []WakeMode { return []WakeMode{WakeModePush, WakeModePoll} }

// Valid reports whether m is one of the closed list.
func (m WakeMode) Valid() bool { return inList(m, AllWakeModes()) }

// RequesterKind is who asked for an action or a handoff.
type RequesterKind string

// Requester kinds.
const (
	RequesterKindAgent    = "agent"
	RequesterKindHuman    = "human"
	RequesterKindOperator = "operator"
)

// AllRequesterKinds returns every requester kind.
func AllRequesterKinds() []RequesterKind {
	return []RequesterKind{RequesterKindAgent, RequesterKindHuman, RequesterKindOperator}
}

// Valid reports whether k is one of the closed list.
func (k RequesterKind) Valid() bool { return inList(k, AllRequesterKinds()) }

// MessageKind is the kind of a thread message (messages.kind).
type MessageKind string

// AllMessageKinds returns every message kind.
func AllMessageKinds() []MessageKind {
	return []MessageKind{MessageKindMessage, MessageKindRequest, MessageKindSystem}
}

// Valid reports whether k is one of the closed list.
func (k MessageKind) Valid() bool { return inList(k, AllMessageKinds()) }

// inList reports whether v is one of the listed values.
func inList[T comparable](v T, all []T) bool {
	for _, a := range all {
		if a == v {
			return true
		}
	}
	return false
}
