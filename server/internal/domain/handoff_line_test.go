package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestCheckHandoffReason(t *testing.T) {
	agent := Actor{Kind: ActorSession, SessionID: 7}
	err := CheckHandoffReason(agent, "abcde", "", "", "high", "", 0, "  ")
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Status != 409 {
		t.Fatalf("no reason: want a 409, got %v", err)
	}
	if want := `Run: odea handoff abcde --effort high --reason "why, in a few words"`; refusal.WhatToDo != want {
		t.Errorf("what_to_do = %q, want %q", refusal.WhatToDo, want)
	}
	if err := CheckHandoffReason(agent, "abcde", "", "", "", "", 0, "context full"); err != nil {
		t.Errorf("with a reason: %v", err)
	}
	if err := CheckHandoffReason(Actor{Kind: ActorOperator}, "abcde", "", "", "", "", 0, ""); err != nil {
		t.Errorf("the human needs no reason: %v", err)
	}
}

func TestHandoffEventData(t *testing.T) {
	own, other := int64(7), int64(8)
	ctxUsed, threshold := 505000, 500000
	medium := HandoffSetup{Tool: "claude-code", Model: "claude-opus-5-5", Effort: "medium"}
	high := HandoffSetup{Tool: "claude-code", Model: "claude-opus-5-5", Effort: "high"}
	base := func(m map[string]any, trigger string) map[string]any {
		m["by"], m["handoff_id"], m["predecessor_session_id"], m["trigger"] = "handoff", int64(3), int64(7), trigger
		return m
	}
	cases := []struct {
		name   string
		h      Handoff
		after  HandoffSetup
		credit bool
		want   map[string]any
	}{
		{"asked by the session itself",
			Handoff{ID: 3, SessionID: 7, TriggerKind: "manual", RequesterKind: "agent", RequesterSessionID: &own, Reason: "a harder\ntask"}, high, false,
			base(map[string]any{"requested_by": "agent", "reason": "a harder task",
				"changes": map[string]any{"effort": []string{"medium", "high"}}}, "manual")},
		{"asked by another session",
			Handoff{ID: 3, SessionID: 7, TriggerKind: "manual", RequesterKind: "agent", RequesterSessionID: &other, Reason: "x"}, medium, false,
			base(map[string]any{"requested_by": "agent", "requester": "someone", "reason": "x"}, "manual")},
		{"asked by the human",
			Handoff{ID: 3, SessionID: 7, TriggerKind: "manual", RequesterKind: "human"}, medium, false,
			base(map[string]any{"requested_by": "human", "requester": "someone"}, "manual")},
		{"automatic",
			Handoff{ID: 3, SessionID: 7, TriggerKind: "auto", RequesterKind: "operator", Reason: "server text", TriggerContext: &ctxUsed, TriggerThreshold: &threshold}, medium, false,
			base(map[string]any{"context": 505000, "threshold": 500000}, "auto")},
		{"account switch",
			Handoff{ID: 3, SessionID: 7, TriggerKind: "auto", RequesterKind: "operator", Reason: "server text"}, HandoffSetup{Tool: "gemini"}, true,
			base(map[string]any{"account_switch": true,
				"changes": map[string]any{"tool": []string{"claude-code", "gemini"}}}, "auto")},
	}
	for _, c := range cases {
		if got := HandoffEventData(c.h, "someone", medium, c.after, c.credit); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, got, c.want)
		}
	}
}

func TestSharedHandoffLineKeepsOnlyTheSessions(t *testing.T) {
	content, got := SharedHandoffLine(map[string]any{
		"by": "handoff", "handoff_id": float64(3), "predecessor": "a@m#abcde", "invited": "a@m#fghij",
		"predecessor_session_id": float64(7), "successor_session_id": float64(8),
		"trigger": "manual", "requested_by": "human", "requester": "someone", "reason": "private",
		"changes": map[string]any{"model": []string{"x", "y"}}, "context": 1, "threshold": 2, "anything_new": "x",
	})
	want := map[string]any{
		"by": "handoff", "predecessor": "a@m#abcde", "invited": "a@m#fghij",
		"predecessor_session_id": float64(7), "successor_session_id": float64(8),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if content != "handoff: a@m#abcde handed over to a@m#fghij" {
		t.Errorf("content = %q", content)
	}

	_, old := SharedHandoffLine(map[string]any{"par": "relais", "relais_id": float64(3), "ancienne": "a", "releve": "b", "raison": "private", "modele": "x"})
	if want := map[string]any{"par": "relais", "ancienne": "a", "releve": "b"}; !reflect.DeepEqual(old, want) {
		t.Errorf("older line: got %v, want %v", old, want)
	}
}

func TestSharedHandoffLineLifecycleStages(t *testing.T) {
	c1, s1 := SharedHandoffLine(map[string]any{
		"by": "handoff", "stage": HandoffLineStageNoteDeposited, "hibernated": true,
		"handoff_id": float64(9), "predecessor": "a@m#Worker", "predecessor_session_id": float64(7),
		"reason": "private", "changes": map[string]any{"model": []string{"x", "y"}},
	})
	want1 := map[string]any{
		"by": "handoff", "stage": HandoffLineStageNoteDeposited, "hibernated": true,
		"predecessor": "a@m#Worker", "predecessor_session_id": float64(7),
	}
	if !reflect.DeepEqual(s1, want1) {
		t.Errorf("note_deposited shared = %v, want %v", s1, want1)
	}
	if c1 != "handoff: a@m#Worker deposited its handoff note (automatic warm hibernation, woken automatically by the next message)" {
		t.Errorf("note_deposited content = %q", c1)
	}

	c2, s2 := SharedHandoffLine(map[string]any{
		"by": "handoff", "stage": HandoffLineStageLaunchRequested,
		"handoff_id": float64(9), "predecessor": "a@m#Worker", "predecessor_session_id": float64(7),
		"action_id": float64(42), "reason": "private",
	})
	want2 := map[string]any{
		"by": "handoff", "stage": HandoffLineStageLaunchRequested,
		"predecessor": "a@m#Worker", "predecessor_session_id": float64(7),
	}
	if !reflect.DeepEqual(s2, want2) {
		t.Errorf("launch_requested shared = %v, want %v", s2, want2)
	}
	if c2 != "handoff: successor launched for a@m#Worker" {
		t.Errorf("launch_requested content = %q", c2)
	}
}
