package operations

import (
	"errors"
	"strings"
	"testing"

	"agora/connector/internal/local"
)

func TestBlockProposeRetired(t *testing.T) {
	g, seenSet := fakeOperations(nil, nil)
	_, err := g.block(A{"operation": "propose", "thread": int64(88), "n": int64(412), "version": int64(3)}, txt("new text"))
	var rl *local.LocalRefusal
	if !errors.As(err, &rl) {
		t.Fatalf("expected LocalRefusal, got %v", err)
	}
	if rl.Code != "retired" || !strings.Contains(rl.WhatToDo, "agora doc reply 88") {
		t.Errorf("unexpected refusal: %+v", rl)
	}
	if len(*seenSet) != 0 {
		t.Errorf("expected no HTTP calls, got %+v", *seenSet)
	}
}

func TestProposalRetired(t *testing.T) {
	for _, op := range []string{"read", "accept", "reject", "withdraw"} {
		g, seenSet := fakeOperations(nil, nil)
		_, err := g.proposal(A{"operation": op, "thread": int64(88), "proposal": int64(15)}, nil)
		var rl *local.LocalRefusal
		if !errors.As(err, &rl) {
			t.Fatalf("%s: expected LocalRefusal, got %v", op, err)
		}
		if rl.Code != "retired" || !strings.Contains(rl.WhatToDo, "agora doc reply 88") {
			t.Errorf("%s: unexpected refusal: %+v", op, rl)
		}
		if len(*seenSet) != 0 {
			t.Errorf("%s: expected no HTTP calls, got %+v", op, *seenSet)
		}
	}
}
