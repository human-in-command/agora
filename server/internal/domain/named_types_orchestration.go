package domain

// ActionState is the state of a connector action (actions.state).
type ActionState string

// AllActionStates returns every action state.
func AllActionStates() []ActionState {
	return []ActionState{
		ActionStateRequested, ActionStateRejected, ActionStateInProgress,
		ActionStateDone, ActionStateFailed, ActionStateCancelled,
	}
}

// Valid reports whether s is one of the closed list.
func (s ActionState) Valid() bool { return inList(s, AllActionStates()) }

// HandoffState is the state of a session handoff (handoffs.state).
type HandoffState string

// AllHandoffStates returns every handoff state.
func AllHandoffStates() []HandoffState {
	return []HandoffState{
		HandoffStateNote, HandoffStateLaunch, HandoffStateHibernated,
		HandoffStateDone, HandoffStateAbandoned,
	}
}

// Valid reports whether s is one of the closed list.
func (s HandoffState) Valid() bool { return inList(s, AllHandoffStates()) }

// HandoffTrigger is what started a handoff (handoffs.trigger_kind).
type HandoffTrigger string

// AllHandoffTriggers returns every handoff trigger.
func AllHandoffTriggers() []HandoffTrigger {
	return []HandoffTrigger{HandoffTriggerManual, HandoffTriggerAuto, HandoffTriggerHibernate}
}

// Valid reports whether t is one of the closed list.
func (t HandoffTrigger) Valid() bool { return inList(t, AllHandoffTriggers()) }
