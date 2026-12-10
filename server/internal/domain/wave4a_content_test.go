package domain

import (
	"strings"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

func TestLastLiveSuccessor(t *testing.T) {
	if got := LastLiveSuccessor(nil); got != nil {
		t.Fatalf("empty chain = %v, want nil", *got)
	}
	dead := []SessionChainLink{{SessionID: 1}, {SessionID: 2}}
	if got := LastLiveSuccessor(dead); got != nil {
		t.Fatalf("dead chain = %v, want nil", *got)
	}
	chain := []SessionChainLink{{SessionID: 1, Alive: false}, {SessionID: 2, Alive: true}, {SessionID: 3, Alive: false}}
	if got := LastLiveSuccessor(chain); got == nil || *got != 2 {
		t.Fatalf("chain with closed tail = %v, want 2", got)
	}
	chain = []SessionChainLink{{SessionID: 1, Alive: true}, {SessionID: 2, Alive: true}}
	if got := LastLiveSuccessor(chain); got == nil || *got != 2 {
		t.Fatalf("latest live = %v, want 2", got)
	}
}

func TestWhomToWake(t *testing.T) {
	tests := []struct {
		name    string
		author  int64
		session *int64
		caller  int64
		lines   []*int64
		chain   []SessionChainLink
		wantOK  bool
		want    *int64
	}{
		{name: "author acts", author: 7, caller: 7, lines: []*int64{nil}},
		{name: "left thread", author: 7, caller: 1, lines: nil},
		{name: "last live successor participates", author: 7, session: i64(10), caller: 1,
			lines: []*int64{i64(10), i64(11)}, chain: []SessionChainLink{{SessionID: 10, Alive: false}, {SessionID: 11, Alive: true}}, wantOK: true, want: i64(11)},
		{name: "whole agent follows live successor", author: 7, session: i64(10), caller: 1,
			lines: []*int64{nil}, chain: []SessionChainLink{{SessionID: 10, Alive: false}, {SessionID: 11, Alive: true}}, wantOK: true, want: i64(11)},
		{name: "whole agent, dead chain", author: 7, session: i64(10), caller: 1,
			lines: []*int64{nil}, chain: []SessionChainLink{{SessionID: 10, Alive: false}}, wantOK: true, want: nil},
		{name: "authoring session still participates", author: 7, session: i64(10), caller: 1,
			lines: []*int64{i64(10)}, chain: []SessionChainLink{{SessionID: 10, Alive: false}}, wantOK: true, want: i64(10)},
		{name: "another session of the agent", author: 7, session: i64(10), caller: 1,
			lines: []*int64{i64(30), i64(20)}, wantOK: true, want: i64(20)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := WhomToWake(tc.author, tc.session, tc.caller, tc.lines, tc.chain)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.AgentID != tc.author {
				t.Fatalf("agent = %d, want %d", got.AgentID, tc.author)
			}
			switch {
			case tc.want == nil && got.SessionID != nil:
				t.Fatalf("session = %d, want whole agent", *got.SessionID)
			case tc.want != nil && (got.SessionID == nil || *got.SessionID != *tc.want):
				t.Fatalf("session = %v, want %d", got.SessionID, *tc.want)
			}
		})
	}
}

func TestToWarnOfEndOwnerFirstOncePerAgent(t *testing.T) {
	blocks := []Block{
		{CreatedBy: 5, CreatedSession: i64(50)},
		{CreatedBy: 9, CreatedSession: i64(90)},
		{CreatedBy: 5, CreatedSession: i64(51)},
		{CreatedBy: 8, ArchivedAt: archivedAt()},
	}
	got := ToWarnOfEnd(9, i64(91), blocks)
	if len(got) != 2 || got[0].AgentID != 9 || *got[0].SessionID != 91 || got[1].AgentID != 5 || *got[1].SessionID != 50 {
		t.Fatalf("recipients = %+v", got)
	}
}

func TestBreadcrumbLineBounded(t *testing.T) {
	subject := strings.Repeat("very long subject ", 40)
	lines := []string{
		LineBlockRemark("alice", 12, 345, subject),
		LineBlockStatus("alice", 12, "kept", 345, subject),
		LineDeckRemark("alice", 12, 345, subject),
		LineBlockCorrection("alice", 12, 345, subject),
		LineDeckReclassified("alice", strings.Repeat("t", 300), true, 7, 345, subject),
		LineProposalDecision("alice", 3, 12, true, 345, subject),
		LineBlockProposal("alice", 3, 12, 345, subject),
		LineDeckFeedback("alice", 7, 345, subject),
		LineDeckDone("alice", 7, strings.Repeat("t", 300), 345, subject, ptr("1 kept, 6 to review")),
	}
	for _, l := range lines {
		if len(l) > BreadcrumbLineMax {
			t.Fatalf("line too long (%d): %q", len(l), l)
		}
		if !strings.Contains(l, "#345") {
			t.Fatalf("line lacks thread reference: %q", l)
		}
	}
	if got := LineDeckDone("alice", 7, "Plan", 345, "S", nil); !strings.Contains(got, "finished reading") {
		t.Fatalf("read deck line = %q", got)
	}
}

func TestDecisionTallyAndHeaders(t *testing.T) {
	kept, redo := "kept", "to_redo"
	heading := "## Section title"
	body := "Real content"
	choices := DefaultDeckChoices()
	byHuman := []BlockRemark{{Author: ActorIdentity{AgentType: "human"}}}
	blocks := []Block{
		{ID: 1, Type: "section", Content: &heading},
		{ID: 2, Type: "text", Content: &body},
		{ID: 3, Type: "text", Content: &body, Choices: choices, Status: &redo},
		{ID: 4, Type: "text", Content: &body, Choices: choices, Status: &kept},
		{ID: 5, Type: "text", Content: &body, Choices: choices},
		{ID: 6, Type: "text", Content: &body, Choices: choices, Remarks: byHuman},
		{ID: 7, Type: "text", Content: &body, Choices: choices, ArchivedAt: archivedAt()},
	}
	if got := DecisionTally(blocks); got != "1 kept, 1 redo, 1 commented, 1 to review" {
		t.Fatalf("tally = %q", got)
	}
	if DecisionTally(blocks[:2]) != "no decisions" {
		t.Fatalf("blocks without choices must not count")
	}
	if !IsBlockHeader("text", &heading) || IsBlockHeader("text", &body) {
		t.Fatalf("header detection wrong")
	}
}

func ptr(s string) *string { return &s }

func archivedAt() *time.Time { t := time.Unix(1, 0); return &t }
