package domain

import (
	"strings"
	"testing"

	"agora/shared/apiv3"
)

// Cross-pair fixtures: a tool served by another provider's account. The
// linked account's provider decides, never the tool's native provider.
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
	accounts := crossPairAccounts()
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	insts := []Installation{claudeOnOpenRouter, opencodeOnAnthropic}
	choices := []InventoryChoice{{MachineID: 10, Kind: "repository_zdr", Key: "/home/dev/private-app", State: "confirmed"}}

	if InstallationGuaranteesZDR(claudeOnOpenRouter, accounts) {
		t.Fatal("claude-code on a non-ZDR account must not guarantee ZDR")
	}
	if !InstallationGuaranteesZDR(opencodeOnAnthropic, accounts) {
		t.Fatal("opencode on a ZDR account must guarantee ZDR")
	}
	if ToolGuaranteesZDRFor("claude-code", insts, accounts) {
		t.Fatal("claude-code with only a non-ZDR account must not guarantee ZDR")
	}
	if !ToolGuaranteesZDRFor("opencode", insts, accounts) {
		t.Fatal("opencode with a ZDR account must guarantee ZDR")
	}
	// No installation of the tool: the tool's native provider decides.
	if !ToolGuaranteesZDRFor("gemini", insts, accounts) || ToolGuaranteesZDRFor("codex", insts, accounts) {
		t.Fatal("tool without installation must fall back to its native provider")
	}
	if ModelGuaranteesZDR(AvailableModel{Tool: "claude-code", Account: "openrouter"}) {
		t.Fatal("a model on a non-ZDR account must not guarantee ZDR")
	}
	if !ModelGuaranteesZDR(AvailableModel{Tool: "opencode", Account: "anthropic"}) {
		t.Fatal("a model on a ZDR account must guarantee ZDR")
	}
	if !ModelGuaranteesZDR(AvailableModel{Tool: "claude-code"}) {
		t.Fatal("a model without an account must fall back to its tool's provider")
	}

	// The usual ZDR tool, linked to a non-ZDR account, is refused on a ZDR
	// repository — and the refusal names the account's provider.
	ref := CheckToolZDRAllowed("claude-code", "private-app", "", insts, accounts, choices)
	if ref == nil || ref.Status != 422 || ref.Code != apiv3.CodeZDRRequired {
		t.Fatalf("claude-code on OpenRouter account = %v, want 422 zdr_required", ref)
	}
	if !strings.Contains(ref.Why, "openrouter") {
		t.Fatalf("refusal must name the account provider, got %q", ref.Why)
	}
	if ref := CheckToolZDRAllowed("opencode", "private-app", "", insts, accounts, choices); ref != nil {
		t.Fatalf("opencode on Anthropic account = %v, want nil", ref)
	}
	if ref := CheckSessionToolZDRAllowed("claude-code", "/home/dev/private-app", "private-app", insts, accounts, choices); ref == nil || ref.Code != apiv3.CodeZDRRequired {
		t.Fatalf("session claude-code on OpenRouter account = %v, want zdr_required", ref)
	}
	if ref := CheckSessionToolZDRAllowed("opencode", "/home/dev/private-app", "private-app", insts, accounts, choices); ref != nil {
		t.Fatalf("session opencode on Anthropic account = %v, want nil", ref)
	}
}

func TestZDRInstallationsCrossPair(t *testing.T) {
	accounts := crossPairAccounts()
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	insts := []Installation{
		claudeOnOpenRouter,           // native ZDR tool, non-ZDR account: out
		opencodeOnAnthropic,          // native non-ZDR tool, ZDR account: kept
		{ID: 3, Tool: "claude-code"}, // unlinked: native provider decides, kept
		{ID: 4, Tool: "codex"},       // unlinked native non-ZDR: out
	}
	got := ZDRInstallations(insts, accounts)
	if len(got) != 2 || got[0].ID != opencodeOnAnthropic.ID || got[1].ID != 3 {
		t.Fatalf("ZDRInstallations = %+v, want [opencode-on-anthropic, unlinked claude-code]", got)
	}
}

func TestFirstPickableCrossPairZDR(t *testing.T) {
	accounts := crossPairAccounts()
	claudeOnOpenRouter, opencodeOnAnthropic := crossPairInsts()
	// opencode (native non-ZDR) on a ZDR account comes first: it is the
	// pickable one, ahead of claude-code (native ZDR) on a non-ZDR account.
	if got := FirstPickable([]Installation{opencodeOnAnthropic, claudeOnOpenRouter}, accounts, nil, true); got != 0 {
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

	// ZDR required: judged on the candidate's account, not its tool.
	a := NewDefaultArbiter()
	got := byModel(a.EvaluateLevelCandidates(catalog, nil, nil, StandardRank, nil, true, nil))
	if c := got["claude-opus-5-5"]; c.Eligible || c.Reason != "zdr_excluded" {
		t.Fatalf("claude-code on OpenRouter account = %+v, want ineligible zdr_excluded", c)
	}
	if c := got["some-model"]; !c.Eligible {
		t.Fatalf("opencode on Anthropic account = %+v, want eligible", c)
	}

	// Suspended account: judged on the candidate's account either.
	a = NewDefaultArbiter()
	a.Suspended = map[string]bool{"openrouter": true}
	got = byModel(a.EvaluateLevelCandidates(catalog, nil, nil, StandardRank, nil, false, nil))
	if c := got["claude-opus-5-5"]; c.Eligible || c.Reason != "suspended" {
		t.Fatalf("claude-code on suspended OpenRouter account = %+v, want ineligible suspended", c)
	}
	if c := got["some-model"]; !c.Eligible {
		t.Fatalf("opencode on Anthropic account = %+v, want eligible despite OpenRouter suspension", c)
	}
}
