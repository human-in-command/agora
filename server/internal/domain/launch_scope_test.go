package domain

import (
	"testing"

	"agora/shared/apiv3"
)

func TestCheckLaunchScope(t *testing.T) {
	session := Actor{Kind: ActorSession, UserID: 1, MachineID: 5, MachineName: "laptop", SessionID: 50}
	everywhere := session
	everywhere.LaunchesElsewhere = true
	machine := Actor{Kind: ActorMachine, UserID: 1, MachineID: 5, MachineName: "laptop", LaunchesElsewhere: true}
	for name, tc := range map[string]struct {
		actor  Actor
		target string
		want   apiv3.RefusalCode
	}{
		"a person, anywhere":                    {Actor{Kind: ActorOperator, UserID: 1}, "server", ""},
		"a session, on its machine":             {session, "laptop", ""},
		"a session, elsewhere":                  {session, "server", CodeLaunchElsewhere},
		"a session, another spelling":           {session, "Laptop", CodeLaunchElsewhere},
		"a session allowed elsewhere":           {everywhere, "server", ""},
		"a machine token alone, on its machine": {machine, "laptop", apiv3.CodeSessionRequired},
		"a machine token alone, elsewhere":      {machine, "server", apiv3.CodeSessionRequired},
		"a guest":                               {Actor{Kind: ActorGateway}, "", apiv3.CodeSessionRequired},
		"nobody":                                {Actor{}, "", apiv3.CodeSessionRequired},
	} {
		checkScope(t, name, CheckLaunchScope(tc.actor, tc.target), tc.want)
	}
}

func TestCheckSessionAndHandoffScope(t *testing.T) {
	session := Actor{Kind: ActorSession, UserID: 1, MachineID: 5, MachineName: "laptop", SessionID: 50}
	everywhere := session
	everywhere.LaunchesElsewhere = true
	machine := Actor{Kind: ActorMachine, UserID: 1, MachineID: 5, MachineName: "laptop", LaunchesElsewhere: true}
	for name, tc := range map[string]struct {
		actor             Actor
		machineID         int64
		session, handoffs apiv3.RefusalCode
	}{
		"a person":                        {Actor{Kind: ActorOperator, UserID: 1}, 6, "", ""},
		"a session, same machine":         {session, 5, "", ""},
		"a session, another machine":      {session, 6, "", CodeLaunchElsewhere},
		"a session allowed elsewhere":     {everywhere, 6, "", ""},
		"a machine token, same machine":   {machine, 5, "", ""},
		"a machine token, another's":      {machine, 6, apiv3.CodeForeignSession, apiv3.CodeForeignSession},
		"a machine token, unknown target": {machine, 0, apiv3.CodeForeignSession, apiv3.CodeForeignSession},
	} {
		checkScope(t, name+" (session)", CheckSessionScope(tc.actor, tc.machineID), tc.session)
		checkScope(t, name+" (handoff)", CheckHandoffScope(tc.actor, tc.machineID), tc.handoffs)
	}
}

func checkScope(t *testing.T, name string, ref *Refusal, want apiv3.RefusalCode) {
	t.Helper()
	if want == "" {
		if ref != nil {
			t.Errorf("%s: refused (%s), want allowed", name, ref.Code)
		}
		return
	}
	if ref == nil || ref.Code != want || ref.Status != statusForbidden || ref.WhatToDo == "" {
		t.Errorf("%s: %+v, want 403 %s saying what to do", name, ref, want)
	}
}
