package domain

import (
	"strings"
	"testing"
	"time"
)

func TestMaxLevelApprovalRule(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	agent := Actor{Kind: ActorSession, UserID: 7, AgentID: 3, SessionID: 11}
	valid := LaunchApproval{
		MessageID:             501,
		ThreadID:              40,
		Found:                 true,
		Kind:                  MessageKindMessage,
		AuthorIsHuman:         true,
		AuthorUserID:          7,
		CreatedAt:             now.Add(-time.Hour),
		LauncherIsParticipant: true,
		LauncherJoinedBefore:  true,
	}

	if ref := CheckLevelPermission(agent, MaxRank, &valid, now); ref != nil {
		t.Fatalf("valid human approval must let the agent launch max, got %v", ref)
	}

	cases := []struct {
		name   string
		mutate func(*LaunchApproval)
		status int
		code   string
	}{
		{"missing message", func(a *LaunchApproval) { a.Found = false }, 404, string(CodeApprovalNotFound)},
		{"launcher not in thread", func(a *LaunchApproval) { a.LauncherIsParticipant = false }, 404, string(CodeApprovalNotFound)},
		{"agent author", func(a *LaunchApproval) { a.AuthorIsHuman = false; a.AuthorUserID = 0 }, 403, string(CodeApprovalNotHuman)},
		{"other human", func(a *LaunchApproval) { a.AuthorUserID = 8 }, 403, string(CodeApprovalNotOwner)},
		{"system line", func(a *LaunchApproval) { a.Kind = MessageKindSystem }, 403, string(CodeApprovalNotHuman)},
		{"written through a session", func(a *LaunchApproval) { a.AuthoredBySession = true }, 403, string(CodeApprovalNotHuman)},
		{"written before the launcher joined", func(a *LaunchApproval) { a.LauncherJoinedBefore = false }, 409, string(CodeApprovalBeforeJoining)},
		{"already used", func(a *LaunchApproval) { a.AlreadyUsed = true }, 409, string(CodeApprovalAlreadyUsed)},
		{"deleted", func(a *LaunchApproval) { a.Deleted = true }, 409, string(CodeApprovalWithdrawn)},
		{"withdrawn", func(a *LaunchApproval) { a.Withdrawn = true }, 409, string(CodeApprovalWithdrawn)},
		{"older than 24 h", func(a *LaunchApproval) { a.CreatedAt = now.Add(-MaxLevelApprovalWindow - time.Minute) }, 409, string(CodeApprovalExpired)},
	}
	for _, tc := range cases {
		a := valid
		tc.mutate(&a)
		ref := CheckLevelPermission(agent, MaxRank, &a, now)
		if ref == nil || ref.Status != tc.status || string(ref.Code) != tc.code {
			t.Fatalf("%s: want %d %s, got %v", tc.name, tc.status, tc.code, ref)
		}
	}

	// Without a cited approval: deterministic 409 naming the flag.
	ref := CheckLevelPermission(agent, MaxRank, nil, now)
	if ref == nil || ref.Status != 409 || ref.Code != CodeHumanApprovalRequired {
		t.Fatalf("want 409 %s, got %v", CodeHumanApprovalRequired, ref)
	}
	if ref.WhatToDo == "" || !strings.Contains(ref.WhatToDo, "--approved-by") {
		t.Fatalf("what_to_do must name --approved-by, got %q", ref.WhatToDo)
	}

	// Human operators are unchanged: no approval needed.
	if RequiresMaxLevelApproval(Actor{Kind: ActorOperator, UserID: 7}, MaxRank) {
		t.Fatal("human operator must launch max without approval")
	}
	// Ranks below max never need approval.
	if RequiresMaxLevelApproval(agent, ExpertRank, 0) {
		t.Fatal("expert level must not need approval")
	}
	// A max model alongside a lower level still needs approval.
	if !RequiresMaxLevelApproval(agent, StandardRank, ModelRank("claude-code", "claude-fable-5-2")) {
		t.Fatal("a max-rank model must need approval")
	}
}

func TestGuardModelRank(t *testing.T) {
	cases := map[string]string{
		"anthropic.claude-fable-5-2":         "claude-fable-5-2",
		"us.anthropic.claude-fable-5-2-v1:0": "claude-fable-5-2-v1",
		"account:zai-plan/GLM-5.3":           "glm-5.3",
		"Claude-Opus-5-5":                    "claude-opus-5-5",
	}
	for in, want := range cases {
		if got := CanonicalModelID(in); got != want {
			t.Fatalf("CanonicalModelID(%q) = %q, want %q", in, got, want)
		}
	}
	if r := GuardModelRank("claude-code", "anthropic.claude-fable-5-2", "", MaxRank, nil, nil); r != MaxRank {
		t.Fatalf("a prefixed max model must rank max, got %d", r)
	}
	if r := GuardModelRank("claude-code", "claude-opus-5-5", "", MaxRank, nil, nil); r == MaxRank || r == 0 {
		t.Fatalf("a known lower model must keep its rank, got %d", r)
	}
	for _, claude := range []string{"claude-mystery-1", "anthropic.mystery-1", "fable"} {
		if r := GuardModelRank("claude-code", claude, "", MaxRank, nil, nil); r != MaxRank {
			t.Fatalf("an unranked Anthropic model must not slip under the threshold, %s got %d", claude, r)
		}
	}
	// Connectors declare unranked defaults outside the Anthropic family.
	for tool, model := range map[string]string{"cursor": "auto", "grok": "grok-build", "vibe": "some-unranked-vibe-model", "opencode": "some-unranked-model"} {
		if r := GuardModelRank(tool, model, "", MaxRank, nil, nil); r != 0 {
			t.Fatalf("an unranked non-Anthropic model must pass, %s/%s got %d", tool, model, r)
		}
	}
	for _, lower := range []string{"claude-opus-4-6", "claude-sonnet-4-5", "anthropic.claude-haiku-9", "opus", "codex-5", "gpt-5.3-codex"} {
		if r := GuardModelRank("claude-code", lower, "", MaxRank, nil, nil); r == MaxRank {
			t.Fatalf("an unlisted version of a family below max must stay below, %s got %d", lower, r)
		}
	}
	if r := GuardModelRank("claude-code", "claude-fable-6", "", MaxRank, nil, nil); r != MaxRank {
		t.Fatalf("an unlisted version of the max family must rank max, got %d", r)
	}
	if r := GuardModelRank("claude-code", "", "", MaxRank, nil, nil); r != 0 {
		t.Fatalf("a blank model ranks 0, got %d", r)
	}
	// The owner's choices rank models: a choice for max, an added model, and
	// a legacy disabled row that does not lower the model.
	choices := []LevelModelChoice{
		{Tool: "claude-code", Provider: "anthropic", LevelRank: MaxRank, ModelID: "claude-opus-5-5"},
		{Tool: "cursor", LevelRank: StandardRank, ModelID: "some-unranked-model"},
	}
	legacy := []UserLevelOverride{
		{Tool: "claude-code", ModelID: "claude-fable-5-2", Rank: 0},
	}
	if r := GuardModelRank("claude-code", "claude-opus-5-5", "", MaxRank, choices, legacy); r != MaxRank {
		t.Fatalf("an owner choice for max must count, got %d", r)
	}
	if r := GuardModelRank("cursor", "some-unranked-model", "", StandardRank, choices, legacy); r != StandardRank {
		t.Fatalf("an owner-chosen model must use its level, got %d", r)
	}
	if r := GuardModelRank("claude-code", "claude-fable-5-2", "", MaxRank, nil, legacy); r != MaxRank {
		t.Fatalf("a disabled legacy row must not lower a max model, got %d", r)
	}
}

// Odea never picks max on its own: no alias resolves to it implicitly, and
// arbitration for any lower level (choice or fallback) never lands on it.
func TestMaxLevelNeverChosenAutomatically(t *testing.T) {
	if rank, ref := ParseLevel("auto"); ref == nil || rank == MaxRank {
		t.Fatalf("'auto' must not resolve to a level, got (%d, %v)", rank, ref)
	}
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	arb := NewDefaultArbiter()
	var models []AvailableModel
	for _, m := range ShippedModels() {
		models = append(models, m)
	}
	saturated := map[string]QuotaAccount{}
	for _, m := range models {
		saturated[m.Account] = QuotaAccount{Provider: m.Account, Quotas: map[string]float64{"5h": 100}, Now: now}
	}
	// Leave only the max model's account unsaturated: the worst case for a leak.
	saturated["anthropic"] = QuotaAccount{Provider: "anthropic", Quotas: map[string]float64{"5h": 0}, Now: now}
	for _, rank := range []int{BasicRank, StandardRank, AdvancedRank, ExpertRank} {
		for _, accounts := range []map[string]QuotaAccount{{}, saturated} {
			if c := arb.Choose(models, accounts, rank, nil); c != nil && c.Model.Rank == MaxRank {
				t.Fatalf("Choose(rank %d) picked max model %s", rank, c.Model.ID)
			}
			if c := arb.Fallback(models, accounts, rank, nil); c != nil && c.Model.Rank == MaxRank {
				t.Fatalf("Fallback(rank %d) picked max model %s", rank, c.Model.ID)
			}
		}
	}
}
