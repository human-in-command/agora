package domain

import (
	"strings"
	"testing"

	"agora/shared/apiv3"
)

func TestTeamSessionLaunchAndHandoff(t *testing.T) {
	inThread := TeamStanding{ThreadIDs: []int64{7, 9}}
	for name, c := range map[string]struct {
		standing TeamStanding
		launch   apiv3.RefusalCode
		other    apiv3.RefusalCode
	}{
		"no team":        {TeamStanding{}, "", ""},
		"liaison":        {TeamStanding{Liaison: true}, CodeLiaisonCannotLaunch, CodeTeamSessionRestricted},
		"launched there": {TeamStanding{Launched: true}, CodeTeamSessionRestricted, CodeTeamSessionRestricted},
		"takes part":     {inThread, CodeTeamSessionRestricted, CodeTeamSessionRestricted},
	} {
		check := func(what string, ref *Refusal, want apiv3.RefusalCode) {
			t.Helper()
			got := apiv3.RefusalCode("")
			if ref != nil {
				got = ref.Code
			}
			if got != want {
				t.Errorf("%s, %s: refusal %q, want %q", name, what, got, want)
			}
		}
		check("launch", CheckTeamSessionLaunch(c.standing), c.launch)
		check("handoff of another session", CheckTeamSessionHandoff(c.standing, 1, 2), c.other)
		check("its own handoff", CheckTeamSessionHandoff(c.standing, 1, 1), "")
	}

	if ref := CheckTeamSessionLaunch(inThread); !strings.Contains(ref.WhatToDo, "#7, #9") {
		t.Errorf("the refusal does not say which threads hold the session: %q", ref.WhatToDo)
	}
	if ref := CheckTeamSessionLaunch(TeamStanding{Launched: true, ThreadIDs: []int64{7}}); strings.Contains(ref.WhatToDo, "#7") {
		t.Errorf("a session launched into a team thread is promised a way out: %q", ref.WhatToDo)
	}
}

func TestCheckTeamThreadLaunch(t *testing.T) {
	open := Thread{ID: 1, State: ThreadStateOpen}
	human := Actor{Kind: ActorOperator, UserID: 1}
	for name, c := range map[string]struct {
		actor  Actor
		th     Thread
		member bool
		want   apiv3.RefusalCode
	}{
		"member from the interface":     {human, open, true, ""},
		"person out of the team":        {human, open, false, apiv3.CodeTeamAccess},
		"administrator out of the team": {Actor{Kind: ActorOperator, UserID: 1, PlatformAdmin: true}, open, false, apiv3.CodeTeamAccess},
		"agent of a member":             {Actor{Kind: ActorSession, UserID: 1, AgentID: 2, SessionID: 3}, open, true, CodeTeamThreadLaunch},
		"machine of a member":           {Actor{Kind: ActorMachine, UserID: 1, MachineID: 4}, open, true, CodeTeamThreadLaunch},
		"guest":                         {Actor{Kind: ActorGateway, GatewayThreadID: 1}, open, true, CodeTeamThreadLaunch},
		"closed thread":                 {human, Thread{ID: 1, State: ThreadStateClosed}, true, apiv3.CodeThreadClosed},
	} {
		got := apiv3.RefusalCode("")
		if ref := CheckTeamThreadLaunch(c.actor, c.th, c.member); ref != nil {
			got = ref.Code
		}
		if got != c.want {
			t.Errorf("%s: refusal %q, want %q", name, got, c.want)
		}
	}
}

func TestTeamThreadSystemLine(t *testing.T) {
	line, data, show := TeamThreadSystemLine("launch_failed", "Session launch failed (codex on host-1): boom",
		[]byte(`{"action":12,"machine":"host-1","tool":"codex","model":"m","reason":"boom"}`))
	if !show || !strings.Contains(string(data), `"action":12`) {
		t.Fatalf("failed launch: show=%v data=%s", show, data)
	}
	for _, private := range []string{"host-1", "codex", "boom"} {
		if strings.Contains(line+string(data), private) {
			t.Errorf("failed launch says %q: %s %s", private, line, data)
		}
	}
	if _, _, show := TeamThreadSystemLine("launch_failed", "refused", []byte(`{"machine":"host-1"}`)); show {
		t.Error("a launch refused at once is said in the team thread")
	}
	line, data, show = TeamThreadSystemLine("invited", "a@host-1#x can no longer be woken", []byte(
		`{"by":"wake_failed","session":"a@host-1#x","session_id":5,"tool":"codex","machine":"host-1","reason":"no sign-in"}`))
	if !show || strings.Contains(line+string(data), "codex") || strings.Contains(line+string(data), "no sign-in") ||
		!strings.Contains(string(data), `"session_id":5`) {
		t.Errorf("wake failure: show=%v %s %s", show, line, data)
	}
	if line, data, show := TeamThreadSystemLine("joined", "hello", []byte(`{"a":1}`)); !show || line != "hello" || string(data) != `{"a":1}` {
		t.Errorf("another line changed: %v %q %s", show, line, data)
	}
}
