package domain

import (
	"strings"
	"testing"

	"agora/shared/apiv3"
)

func TestCheckSpawnChoice(t *testing.T) {
	agent := Actor{Kind: ActorSession, UserID: 1, AgentID: 2, SessionID: 3}
	human := Actor{Kind: ActorOperator, UserID: 1}
	cases := []struct {
		name                                string
		actor                               Actor
		liaison                             bool
		level, tool, model, effort, because string
		approvedBy                          int64
		want                                apiv3.RefusalCode
	}{
		{name: "nothing given", actor: agent, want: apiv3.CodeLevelRequired},
		{name: "auto tool and default model count as nothing", actor: agent, tool: "auto", model: "default", want: apiv3.CodeLevelRequired},
		{name: "a level alone", actor: agent, level: "standard"},
		{name: "a tool without a reason", actor: agent, tool: "codex", want: apiv3.CodeChoiceReasonRequired},
		{name: "a tool with a level, still imposed", actor: agent, tool: "codex", level: "advanced", want: apiv3.CodeChoiceReasonRequired},
		{name: "a model without a reason", actor: agent, model: "gpt-6", want: apiv3.CodeChoiceReasonRequired},
		{name: "an effort alone", actor: agent, effort: "high", want: apiv3.CodeChoiceReasonRequired},
		{name: "both apply: the second question only", actor: agent, effort: "high", level: "", want: apiv3.CodeChoiceReasonRequired},
		{name: "a reason answers", actor: agent, tool: "codex", because: "the human asked for codex"},
		{name: "approved-by answers", actor: agent, model: "claude-opus-5-5", approvedBy: 42},
		{name: "a human from the screen is never asked", actor: human},
		{name: "a liaison is never asked", actor: agent, liaison: true, tool: "codex"},
	}
	for _, c := range cases {
		ref := CheckSpawnChoice(c.actor, c.liaison, c.level, c.tool, c.model, c.effort, c.because, c.approvedBy)
		if c.want == "" {
			if ref != nil {
				t.Errorf("%s: refused with %s", c.name, ref.Code)
			}
			continue
		}
		if ref == nil || ref.Code != c.want || ref.HTTPStatus() != 409 || ref.WhatToDo == "" {
			t.Errorf("%s: got %+v, want 409 %s", c.name, ref, c.want)
		}
	}
	ref := CheckSpawnChoice(agent, false, "", "", "", "", "", 0)
	for _, lvl := range []string{"basic", "standard", "advanced", "expert", "max"} {
		if !strings.Contains(ref.WhatToDo, lvl+":") {
			t.Errorf("the level refusal does not describe %s: %q", lvl, ref.WhatToDo)
		}
	}
}

func TestOneLineFoldsAndBounds(t *testing.T) {
	if got := OneLine("  a \n\t b  ", 200); got != "a b" {
		t.Errorf("OneLine = %q", got)
	}
	if got := OneLine(strings.Repeat("é", 300), BecauseMaxRunes); len([]rune(got)) != BecauseMaxRunes {
		t.Errorf("OneLine kept %d runes", len([]rune(got)))
	}
}
