package app

import (
	"context"
	"testing"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// A level only steers Agora's arbitration: with an explicit tool or model it
// was silently ignored, so the combination is refused (#125). Likewise a
// worktree isolation the resolved tool cannot honor.
func TestLaunchRefusesOptionsItWouldIgnore(t *testing.T) {
	installations := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code", Capabilities: []byte(`{"models":["claude-sonnet-5-5"]}`)},
		{ID: 2, MachineID: 10, Tool: "codex", Capabilities: []byte(`{"models":["gpt-6"]}`)},
	}
	svc, _, _ := newSpawnCatalogTestEnv(installations, nil, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	ctx := context.Background()

	_, err := svc.LaunchSession(ctx, actor, LaunchSessionInput{
		Machine: "workstation", Tool: "claude-code", Level: "advanced", Role: "Worker",
	})
	assertRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.LaunchSession(ctx, actor, LaunchSessionInput{
		Machine: "workstation", Model: "claude-sonnet-5-5", Level: "standard", Role: "Worker",
	})
	assertRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.LaunchSession(ctx, actor, LaunchSessionInput{
		Machine: "workstation", Tool: "codex", Isolation: "worktree", Role: "Worker",
	})
	assertRefusal(t, err, 422, apiv3.CodeInvalidField)

	// Each option alone still launches.
	if _, err := svc.LaunchSession(ctx, actor, LaunchSessionInput{
		Machine: "workstation", Tool: "claude-code", Isolation: "worktree", Role: "Worker",
	}); err != nil {
		t.Fatalf("claude-code with worktree isolation: %v", err)
	}
	if _, err := svc.LaunchSession(ctx, actor, LaunchSessionInput{
		Machine: "workstation", Tool: "claude-code", Isolation: "none", Role: "Worker",
	}); err != nil {
		t.Fatalf("claude-code without isolation: %v", err)
	}
}

func TestCheckLevelWithoutExplicitChoice(t *testing.T) {
	cases := []struct {
		level, tool, model string
		refused            bool
	}{
		{"", "codex", "gpt-6", false},
		{"advanced", "", "", false},
		{"advanced", "auto", "", false},
		{"advanced", "codex", "", true},
		{"advanced", "", "gpt-6", true},
		{"advanced", "codex", "gpt-6", true},
	}
	for _, c := range cases {
		ref := domain.CheckLevelWithoutExplicitChoice(c.level, c.tool, c.model)
		if (ref != nil) != c.refused {
			t.Fatalf("level=%q tool=%q model=%q: refused=%v, want %v", c.level, c.tool, c.model, ref != nil, c.refused)
		}
		if ref != nil && (ref.HTTPStatus() != 422 || ref.Code != apiv3.CodeInvalidField || ref.WhatToDo == "") {
			t.Fatalf("level=%q tool=%q model=%q: got %d/%s", c.level, c.tool, c.model, ref.HTTPStatus(), ref.Code)
		}
	}
}
