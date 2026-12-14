package domain

import (
	"testing"
	"time"
)

func TestDeckDoneTally(t *testing.T) {
	human := BlockRemark{Author: ActorIdentity{AgentType: "human"}}
	agent := BlockRemark{Author: ActorIdentity{AgentType: "claude-code"}}
	now := time.Now()
	resolved := BlockRemark{Author: ActorIdentity{AgentType: "human"}, ResolvedAt: &now}

	if got := DeckDoneTally(Deck{Nature: "read", GlobalRemarks: []BlockRemark{agent, resolved}}); got != nil {
		t.Fatalf("read deck without open human remark: got %q", *got)
	}
	one := DeckDoneTally(Deck{Nature: "read", Blocks: []Block{{Remarks: []BlockRemark{human, agent}}}})
	if one == nil || *one != "1 remark" {
		t.Fatalf("read deck with one remark: got %v", one)
	}
	two := DeckDoneTally(Deck{Nature: "decide", GlobalRemarks: []BlockRemark{human, human}})
	if two == nil || *two != "2 remarks, no decisions" {
		t.Fatalf("decide deck with two remarks: got %v", two)
	}
}
