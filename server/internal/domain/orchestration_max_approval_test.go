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
		AuthorIsHuman:         true,
		AuthorUserID:          7,
		CreatedAt:             now.Add(-time.Hour),
		LauncherIsParticipant: true,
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

// Agora never picks max on its own: no alias resolves to it implicitly, and
// arbitration for any lower level (choice or fallback) never lands on it.
func TestMaxLevelNeverChosenAutomatically(t *testing.T) {
	if rank, ref := ParseLevel("auto"); ref == nil || rank == MaxRank {
		t.Fatalf("'auto' must not resolve to a level, got (%d, %v)", rank, ref)
	}
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	arb := NewDefaultArbiter()
	var models []AvailableModel
	for _, m := range BuiltinModelCatalog {
		models = append(models, m)
	}
	saturated := map[string]QuotaAccount{}
	for _, m := range models {
		saturated[m.Account] = QuotaAccount{Provider: m.Account, Quotas: map[string]float64{"5h": 100}, Now: now}
	}
	// Leave only the max model's account unsaturated: the worst case for a leak.
	saturated["anthropic"] = QuotaAccount{Provider: "anthropic", Quotas: map[string]float64{"5h": 0}, Now: now}
	for _, rank := range []int{FastRank, StandardRank, AdvancedRank, ExpertRank} {
		for _, accounts := range []map[string]QuotaAccount{{}, saturated} {
			if c := arb.Choose(models, accounts, rank, nil, nil); c != nil && c.Model.Rank == MaxRank {
				t.Fatalf("Choose(rank %d) picked max model %s", rank, c.Model.ID)
			}
			if c := arb.Fallback(models, accounts, rank, nil, nil); c != nil && c.Model.Rank == MaxRank {
				t.Fatalf("Fallback(rank %d) picked max model %s", rank, c.Model.ID)
			}
		}
	}
}
