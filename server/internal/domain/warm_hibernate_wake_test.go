package domain

import (
	"testing"
	"time"
)

func TestMessageWakesHibernatedSession(t *testing.T) {
	const sessionID, agentID = int64(70), int64(7)
	other := int64(99)
	mine := sessionID
	parentMine := &mine
	parentOther := &other

	cases := []struct {
		name   string
		human  bool
		msg    Message
		parent *int64
		want   bool
	}{
		{name: "human message always wakes", human: true, msg: Message{}, want: true},
		{name: "agent message without request or reply stays asleep", msg: Message{}, want: false},
		{
			name: "request addressed to the session wakes it",
			msg:  Message{RequestStatuses: []RequestStatus{{SessionID: &mine}}},
			want: true,
		},
		{
			name: "request addressed to another session does not",
			msg:  Message{RequestStatuses: []RequestStatus{{SessionID: &other}}},
			want: false,
		},
		{
			name: "request addressed to the agent of the session wakes it",
			msg:  Message{RequestStatuses: []RequestStatus{{AgentID: agentID}}},
			want: true,
		},
		{
			name:   "reply to one of its messages wakes it",
			msg:    Message{ReplyTo: &mine},
			parent: parentMine,
			want:   true,
		},
		{
			name:   "reply to another author's message does not",
			msg:    Message{ReplyTo: &other},
			parent: parentOther,
			want:   false,
		},
		{
			name:   "defaulted reply target is not a reply",
			msg:    Message{ReplyTo: &mine, ReplyToDefaulted: true},
			parent: parentMine,
			want:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MessageWakesHibernatedSession(tc.human, tc.msg, sessionID, agentID, tc.parent)
			if got != tc.want {
				t.Fatalf("MessageWakesHibernatedSession = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToolOutOfCredit(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	later := now.Add(2 * time.Hour)
	past := now.Add(-time.Hour)
	full := 100.0
	low := 40.0

	exhausted := []QuotaWindow{{Utilization: &full, ResetsAt: &later, MeasuredAt: now}}
	room := []QuotaWindow{{Utilization: &low, ResetsAt: &later, MeasuredAt: now}}
	resetAlready := []QuotaWindow{{Utilization: &full, ResetsAt: &past, MeasuredAt: now}}
	unmeasured := []QuotaWindow{{ResetsAt: &later, MeasuredAt: now}}

	if ToolOutOfCredit(nil, now) {
		t.Fatal("no subscription serving the tool must not count as out of credit")
	}
	if !ToolOutOfCredit([][]QuotaWindow{exhausted}, now) {
		t.Fatal("a single exhausted subscription must make the tool out of credit")
	}
	if ToolOutOfCredit([][]QuotaWindow{exhausted, room}, now) {
		t.Fatal("one subscription with room must keep the tool in credit")
	}
	if ToolOutOfCredit([][]QuotaWindow{resetAlready}, now) {
		t.Fatal("a window past its reset is empty again")
	}
	if ToolOutOfCredit([][]QuotaWindow{unmeasured}, now) {
		t.Fatal("a window without a measure must not count as exhausted")
	}
}
