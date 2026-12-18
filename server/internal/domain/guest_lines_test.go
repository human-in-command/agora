package domain

import (
	"strings"
	"testing"
)

func TestGuestAuthorNameIsNeverInternal(t *testing.T) {
	gw := GatewayRecord{ID: 7, AgentID: 70, Name: "Partner"}
	for _, tc := range []struct {
		author ActorIdentity
		want   string
	}{
		{ActorIdentity{AgentID: 1, Name: "secret-project", AgentType: "claude-code", SessionRole: "Builder"}, "Builder"},
		{ActorIdentity{AgentID: 1, Name: "secret-project", AgentType: "claude-code"}, "Agent · " + PublicAgentToolLabel("claude-code")},
		{ActorIdentity{AgentID: 1, Name: "secret-project"}, "Agent"},
		{ActorIdentity{AgentID: 2, Name: "owner", AgentType: "human"}, "owner"},
		{ActorIdentity{AgentID: 70, Name: "guest-1234", AgentType: "guest"}, "Partner"},
		{ActorIdentity{AgentID: 80, Name: "guest-5678", AgentType: "guest"}, "Guest"},
	} {
		if got := GuestAuthorName(tc.author, gw); got != tc.want {
			t.Errorf("%+v reads as %q, want %q", tc.author, got, tc.want)
		}
	}
}

func TestGuestThreadLineShowsOnlyWhatIsAllowed(t *testing.T) {
	gw := GatewayRecord{ID: 7, Name: "Guest"}
	const secret = "dev@workstation#abcde: internal reason"
	type data = map[string]any

	for _, tc := range []struct {
		event string
		data  data
		want  string
	}{
		{"joined", data{"by": "agent", "who": "dev@workstation"}, GuestLineJoined},
		{"joined", data{"by": "launch", "invited": "dev@workstation#abcde", "session_id": 4.0}, GuestLineJoined},
		{"joined", data{"par": "agent", "qui": "dev@workstation"}, GuestLineJoined},
		{"invited", data{"invite": "dev@workstation#abcde", "qui": "lead@workstation"}, GuestLineJoined},
		{"invited", data{"invite": "dev@workstation", "par": "lancement", "historique": true}, GuestLineJoined},
		{"left", nil, GuestLineLeft},
		{"left", data{"auto": false, "who": "dev@workstation", "reason": "done"}, GuestLineLeft},
		{"removed", data{"retire": "dev@workstation", "cause": "session_terminee"}, GuestLineLeft},
		{"removed", data{"by": "system", "removed": "dev@workstation#abcde", "reason": "done"}, GuestLineLeft},
		{"closed", data{"conclusion": "internal"}, GuestLineClosed},
		{"closed_cold", nil, GuestLineClosed},
		{"closed_no_agent", data{"wakeups": []any{}}, GuestLineClosed},
		{"reopened", data{"reason": "internal"}, GuestLineReopened},
		{"joined", data{"par": "passerelle", "passerelle": 7.0}, secret},
		{"removed", data{"by": "gateway", "gateway": 7.0, "stage": "expired"}, secret},
		{"invited", data{"par": "passerelle", "qui": "Guest"}, secret},
	} {
		got, ok := GuestThreadLine(MessageKindSystem, tc.event, secret, tc.data, gw, nil)
		if !ok || got != tc.want {
			t.Errorf("%s %v = (%q, %v), want %q", tc.event, tc.data, got, ok, tc.want)
		}
	}

	for _, tc := range []struct {
		event string
		data  data
	}{
		{"", nil},
		{"an_event_of_tomorrow", nil},
		{"opened", nil},
		{"renamed", nil},
		{"goal", nil},
		{"wake", nil},
		{"launch", nil},
		{"launch_failed", nil},
		{"end_requested", nil},
		{"end_done", nil},
		{"document", data{"action": "deposit"}},
		{"document_remark", nil},
		{"block_status", nil},
		{"question_closed", nil},
		{"request_withdrawn", nil},
		{"gateway_proposal", data{"gateway_id": 7.0}},
		{"invited", nil},
		{"invited", data{"by": "handoff", "handoff_id": 3.0, "invited": "dev@workstation#abcde"}},
		{"invited", data{"par": "relais", "releve": "dev@workstation", "ancienne": "dev@workstation"}},
		{"joined", data{"by": "handoff"}},
		{"removed", data{"par": "relais", "retire": "dev@workstation"}},
		{"invited", data{"by": "credit_exhausted", "session": "dev@workstation#abcde"}},
		{"invited", data{"by": "wake_failed", "session": "dev@workstation#abcde"}},
		{"invited", data{"by": ThreadZDREvent, "label": "Tool", "client": false}},
		{"invited", data{"by": ThreadZDREvent, "label": "Tool", "client": true, "sessions": []any{"dev"}}},
		{"invited", data{"invite": "dev@workstation", "state": "pending"}},
		{"invited", data{"invite": "dev@workstation", "attente": "posee"}},
		{"invited", data{"invitee": "dev@workstation", "pending": "expired"}},
		{"joined", data{"par": "passerelle", "passerelle": 8.0}},
		{"invited", data{"by": "gateway", "gateway_id": 8.0}},
		{"invited", data{"par": "passerelle", "qui": "Other"}},
	} {
		if got, ok := GuestThreadLine(MessageKindSystem, tc.event, secret, tc.data, gw, nil); ok {
			t.Errorf("%s %v is shown to the guest: %q", tc.event, tc.data, got)
		}
	}

	if _, ok := GuestThreadLine(MessageKindSystem, "joined", secret, data{"par": "passerelle", "qui": "Guest"}, gw, map[string]struct{}{"Guest": {}}); ok {
		t.Error("a name two guests share does not tell whose line it is")
	}
	for _, kind := range []string{MessageKindMessage, MessageKindRequest} {
		if got, ok := GuestThreadLine(kind, "", "Hello", nil, gw, nil); !ok || got != "Hello" {
			t.Errorf("%s = (%q, %v), want it unchanged", kind, got, ok)
		}
	}
	for _, line := range []string{GuestLineJoined, GuestLineLeft, GuestLineClosed, GuestLineReopened} {
		if strings.ContainsAny(line, "@#") {
			t.Errorf("%q is not neutral", line)
		}
	}
}
