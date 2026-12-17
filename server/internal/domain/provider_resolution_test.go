package domain

import (
	"testing"
)

// Cross-pair fixtures: one tool served by another provider's account.
func crossPairAccounts() []ToolAccount {
	return []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic"},
	}
}

func crossPairInsts() (claudeOnOpenRouter, opencodeOnAnthropic Installation) {
	orID, anID := int64(7), int64(8)
	caps := []byte(`{"repositories":[{"name":"private-app","path":"/home/dev/private-app"}]}`)
	return Installation{ID: 1, MachineID: 10, Tool: "claude-code", ToolAccountID: &orID, Capabilities: caps},
		Installation{ID: 2, MachineID: 10, Tool: "opencode", ToolAccountID: &anID, Capabilities: caps}
}

func TestInstallationProviderJudgesLinkedAccount(t *testing.T) {
	accounts := crossPairAccounts()
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	if got := InstallationProvider(claudeOnOpenRouter, accounts); got != "openrouter" {
		t.Fatalf("claude-code on an OpenRouter account: provider = %q, want openrouter", got)
	}
	if got := InstallationProvider(opencodeOnAnthropic, accounts); got != "anthropic" {
		t.Fatalf("opencode on an Anthropic account: provider = %q, want anthropic", got)
	}
	if got := InstallationProvider(Installation{Tool: "claude-code"}, accounts); got != "anthropic" {
		t.Fatalf("unlinked claude-code: provider = %q, want anthropic (tool fallback)", got)
	}
	if got := ToolInstallationsProvider("claude-code", []Installation{claudeOnOpenRouter}, accounts); got != "openrouter" {
		t.Fatalf("tool installations provider = %q, want openrouter", got)
	}
	// Several accounts behind one tool name: a name alone cannot say which one
	// a report belongs to.
	anID := int64(8)
	other := Installation{ID: 3, MachineID: 10, Tool: "claude-code", ToolAccountID: &anID}
	if got := ToolInstallationsProvider("claude-code", []Installation{claudeOnOpenRouter, other}, accounts); got != "" {
		t.Fatalf("ambiguous tool installations provider = %q, want empty", got)
	}
}

func TestToolInstallationsProviderOnMachine(t *testing.T) {
	accounts := crossPairAccounts()
	orID, anID := int64(7), int64(8)
	// The same tool on two machines, each on another provider's account:
	// ambiguous owner-wide, unambiguous per machine.
	insts := []Installation{
		{ID: 1, MachineID: 1, Tool: "claude-code", ToolAccountID: &anID},
		{ID: 2, MachineID: 2, Tool: "claude-code", ToolAccountID: &orID},
	}
	if got := ToolInstallationsProvider("claude-code", insts, accounts); got != "" {
		t.Fatalf("owner-wide provider = %q, want empty (ambiguous)", got)
	}
	if got := ToolInstallationsProviderOnMachine("claude-code", 1, insts, accounts); got != "anthropic" {
		t.Fatalf("machine 1 provider = %q, want anthropic", got)
	}
	if got := ToolInstallationsProviderOnMachine("claude-code", 2, insts, accounts); got != "openrouter" {
		t.Fatalf("machine 2 provider = %q, want openrouter", got)
	}
	if got := ToolInstallationsProviderOnMachine("claude-code", 0, insts, accounts); got != "" {
		t.Fatalf("no machine filter provider = %q, want empty (ambiguous)", got)
	}
	if got := ToolInstallationsProviderOnMachine("claude-code", 99, insts, accounts); got != "" {
		t.Fatalf("unknown machine provider = %q, want empty", got)
	}
}

func TestCrossPairZDRJudgesLinkedAccount(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
	}
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	insts := []Installation{claudeOnOpenRouter, opencodeOnAnthropic}
	client := ProjectMarks{Name: "private-app", ClientZDR: true}

	// Fail-closed: claude-code on unmarked OpenRouter account is refused with 409 client_zdr_required.
	ref := CheckProjectTool(client, "claude-code", insts, accounts)
	if ref == nil || ref.Status != 409 || ref.Code != CodeClientZDRRequired {
		t.Fatalf("claude-code on unmarked OpenRouter account = %v, want 409 client_zdr_required", ref)
	}
	// opencode on ZDR-marked Anthropic account is allowed.
	if ref := CheckProjectTool(client, "opencode", insts, accounts); ref != nil {
		t.Fatalf("opencode on ZDR-marked Anthropic account = %v, want nil", ref)
	}
}

func TestInstallationsForProjectCrossPair(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
	}
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	insts := []Installation{
		claudeOnOpenRouter,           // native ZDR tool, unmarked account: out
		opencodeOnAnthropic,          // native non-ZDR tool, ZDR account: kept
		{ID: 3, Tool: "claude-code"}, // unlinked, anthropic marked ZDR: kept
		{ID: 4, Tool: "codex"},       // unlinked, openai unmarked: out
	}
	got := InstallationsForProject(insts, accounts, ProjectMarks{ClientZDR: true})
	if len(got) != 2 || got[0].ID != opencodeOnAnthropic.ID || got[1].ID != 3 {
		t.Fatalf("InstallationsForProject = %+v, want [opencode-on-anthropic, unlinked claude-code]", got)
	}
}

func TestFirstPickableCrossPairZDR(t *testing.T) {
	accounts := []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
	}
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	usable := InstallationsForProject([]Installation{claudeOnOpenRouter, opencodeOnAnthropic}, accounts, ProjectMarks{ClientZDR: true})
	if len(usable) != 1 || usable[0].ID != opencodeOnAnthropic.ID {
		t.Fatalf("usable = %+v, want [opencodeOnAnthropic]", usable)
	}
	if got := FirstPickable(usable, accounts, nil); got != 0 {
		t.Fatalf("FirstPickable = %d, want 0 (the installation on the ZDR account)", got)
	}
}

func TestCheckToolNotSuspendedCrossPair(t *testing.T) {
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	insts := []Installation{claudeOnOpenRouter, opencodeOnAnthropic}

	suspendedOR := []ToolAccount{
		{ID: 7, Provider: "openrouter", Suspended: true},
		{ID: 8, Provider: "anthropic"},
	}
	if ref := CheckToolNotSuspended("claude-code", insts, suspendedOR); ref == nil {
		t.Fatal("claude-code on a suspended OpenRouter account must be refused")
	}
	if ref := CheckToolNotSuspended("opencode", insts, suspendedOR); ref != nil {
		t.Fatalf("opencode on an Anthropic account must not be refused by OpenRouter's suspension, got %v", ref)
	}

	suspendedAN := []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic", Suspended: true},
	}
	if ref := CheckToolNotSuspended("opencode", insts, suspendedAN); ref == nil {
		t.Fatal("opencode on a suspended Anthropic account must be refused")
	}
}

func TestEvaluateLevelCandidatesCrossPair(t *testing.T) {
	catalog := []AvailableModel{
		{ID: "claude-opus-5-5", Rank: StandardRank, Account: "openrouter", Tool: "claude-code"},
		{ID: "some-model", Rank: StandardRank, Account: "anthropic", Tool: "opencode"},
	}
	byModel := func(got []LevelCandidate) map[string]LevelCandidate {
		out := make(map[string]LevelCandidate, len(got))
		for _, c := range got {
			out[c.ModelID] = c
		}
		return out
	}

	// ZDR required: judged on the candidate's account mark, fail-closed for unmarked.
	accounts := []ToolAccount{
		{ID: 7, Provider: "openrouter"},
		{ID: 8, Provider: "anthropic", ZDR: ZDRMarkYes},
	}
	a := NewDefaultArbiter().ForProject(ProjectMarks{ClientZDR: true}, accounts)
	got := byModel(a.EvaluateLevelCandidates(catalog, nil, nil, nil, StandardRank, nil, nil))
	if c := got["claude-opus-5-5"]; c.Eligible || c.Reason != "zdr_excluded" {
		t.Fatalf("claude-code on OpenRouter account = %+v, want ineligible zdr_excluded", c)
	}
	if c := got["some-model"]; !c.Eligible {
		t.Fatalf("opencode on Anthropic account = %+v, want eligible", c)
	}

	// Suspended account: judged on the candidate's account either.
	a = NewDefaultArbiter()
	a.Suspended = map[string]bool{"openrouter": true}
	got = byModel(a.EvaluateLevelCandidates(catalog, nil, nil, nil, StandardRank, nil, nil))
	if c := got["claude-opus-5-5"]; c.Eligible || c.Reason != "suspended" {
		t.Fatalf("claude-code on suspended OpenRouter account = %+v, want ineligible suspended", c)
	}
	if c := got["some-model"]; !c.Eligible {
		t.Fatalf("opencode on Anthropic account = %+v, want eligible despite OpenRouter suspension", c)
	}
}
