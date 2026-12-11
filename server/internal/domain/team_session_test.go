package domain

import (
	"strings"
	"testing"

	"agora/shared/apiv3"
)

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
	for _, event := range []string{"launch_done", "end_warned", "end_requested", "end_failed"} {
		if _, _, show := TeamThreadSystemLine(event, "Session spawned on host-1", []byte(`{"action":12}`)); show {
			t.Errorf("%s is said in the team thread", event)
		}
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
