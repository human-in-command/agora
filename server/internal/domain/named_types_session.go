package domain

// SessionState is the structural state of a session as the pulse, the session
// sheet and the delivery receipts show it. It is not the activity of the agent
// (working, waiting, idle) nor the presence of a person (available, busy, away).
type SessionState string

// Session states.
const (
	SessionStateListening   = "listening"
	SessionStateBusy        = "busy"
	SessionStateUnreachable = "unreachable"
	SessionStateInactive    = "inactive"
	SessionStateEnded       = "ended"
	SessionStateHibernated  = "hibernated"
	SessionStateInterface   = "interface"
	SessionStateNoSession   = "no_session"
)

// AllSessionStates returns every session state.
func AllSessionStates() []SessionState {
	return []SessionState{
		SessionStateListening, SessionStateBusy, SessionStateWillNotAnswer,
		SessionStateUnreachable, SessionStateInactive, SessionStateEnded,
		SessionStateHibernated, SessionStateInterface, SessionStateNoSession,
	}
}

// Valid reports whether s is one of the closed list.
func (s SessionState) Valid() bool { return inList(s, AllSessionStates()) }

// AuditActorKind is who did what in the audit log (audit_log.actor_kind). It is
// not ActorKind, which classifies the credential of an incoming request.
type AuditActorKind string

// Audit actor kinds.
const (
	AuditActorUser    = "user"
	AuditActorAgent   = "agent"
	AuditActorService = "service"
	AuditActorSystem  = "system"
)

// AllAuditActorKinds returns every audit actor kind.
func AllAuditActorKinds() []AuditActorKind {
	return []AuditActorKind{AuditActorUser, AuditActorAgent, AuditActorService, AuditActorSystem}
}

// Valid reports whether k is one of the closed list.
func (k AuditActorKind) Valid() bool { return inList(k, AllAuditActorKinds()) }
