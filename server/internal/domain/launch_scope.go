package domain

import "agora/shared/apiv3"

// CodeLaunchElsewhere refuses a launch on a machine the caller's own may not launch on.
const CodeLaunchElsewhere apiv3.RefusalCode = "launch_elsewhere"

// CheckLaunchScope says whether actor may launch a session on the machine named
// targetMachine. A person signed in to the interface launches on any of their machines; an
// agent session on its own machine, and on the others when its machine may launch
// elsewhere. A machine token alone launches nothing: a launch is asked by someone.
//
// The refusal reads the same whether or not the target machine exists: it is checked
// before anything is read about it.
func CheckLaunchScope(actor Actor, targetMachine string) *Refusal {
	switch actor.Kind {
	case ActorOperator:
		return nil
	case ActorSession:
		if targetMachine == actor.MachineName || actor.LaunchesElsewhere {
			return nil
		}
		return launchElsewhereRefusal()
	}
	return Forbidden(
		apiv3.CodeSessionRequired,
		"A launch is asked by an agent session, or by a person in the interface.",
		"Launch from a session (`agora spawn`), or from the interface.",
	)
}

// CheckSessionScope says whether actor may act on a session that runs on machineID as the
// machine it runs on would: ask its handoff, deposit its note, end it, set its effort. A
// machine token alone reaches the sessions of its own machine.
func CheckSessionScope(actor Actor, machineID int64) *Refusal {
	if actor.Kind == ActorMachine && actor.MachineID != machineID {
		return Forbidden(
			apiv3.CodeForeignSession,
			"This session belongs to another machine.",
			"Use a session of that machine, or the interface.",
		)
	}
	return nil
}

// CheckHandoffScope says whether actor may ask the handoff of a session that runs on
// machineID: its successor is launched there.
func CheckHandoffScope(actor Actor, machineID int64) *Refusal {
	if ref := CheckSessionScope(actor, machineID); ref != nil {
		return ref
	}
	if actor.Kind == ActorSession && actor.MachineID != machineID && !actor.LaunchesElsewhere {
		return launchElsewhereRefusal()
	}
	return nil
}

func launchElsewhereRefusal() *Refusal {
	return Forbidden(
		CodeLaunchElsewhere,
		"The agents of this machine launch sessions on this machine only.",
		"Ask a session of the other machine, in a thread, to launch it; or the owner allows it on the card of your machine, in the interface (Machines, Settings).",
	)
}
