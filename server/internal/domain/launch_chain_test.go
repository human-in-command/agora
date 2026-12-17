package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestLaunchChoice(t *testing.T) {
	if got := LaunchChoice("", "", "", false); got != ChoiceOdea {
		t.Errorf("LaunchChoice(level only) = %q, want %q", got, ChoiceOdea)
	}
	for name, args := range map[string]struct {
		tool, model, effort string
		account             bool
	}{
		"tool given":    {tool: "grok"},
		"model given":   {model: "grok-4.7"},
		"effort given":  {effort: "high"},
		"account given": {account: true},
	} {
		if got := LaunchChoice(args.tool, args.model, args.effort, args.account); got != ChoiceRequester {
			t.Errorf("%s: LaunchChoice = %q, want %q", name, got, ChoiceRequester)
		}
	}
}

func TestChoiceOfParams(t *testing.T) {
	// The incident's launch: level standard, nothing imposed — but the stored
	// parameters carry the resolved tool and model, so only the choice field says.
	odea := []byte(`{"tool":"grok","model":"grok-4.7","level":"standard","choice":"odea"}`)
	if got := ChoiceOfParams(odea); got != ChoiceOdea {
		t.Errorf("ChoiceOfParams(choice=odea) = %q, want %q", got, ChoiceOdea)
	}
	imposed := []byte(`{"tool":"grok","model":"grok-4.7","choice":"requester"}`)
	if got := ChoiceOfParams(imposed); got != ChoiceRequester {
		t.Errorf("ChoiceOfParams(choice=requester) = %q, want %q", got, ChoiceRequester)
	}
	// Older actions have no choice field: they count as requester, no retry.
	legacy := []byte(`{"tool":"grok","model":"grok-4.7","level":"standard"}`)
	if got := ChoiceOfParams(legacy); got != ChoiceRequester {
		t.Errorf("ChoiceOfParams(no field) = %q, want %q", got, ChoiceRequester)
	}
}

func TestRetryableFirstTurnFailure(t *testing.T) {
	for _, kind := range []apiv3.TurnFailureKind{
		apiv3.TurnFailureQuota, apiv3.TurnFailureModelGone, apiv3.TurnFailureNetwork, apiv3.TurnFailureSignIn,
	} {
		if !RetryableFirstTurnFailure(kind, ChoiceOdea) {
			t.Errorf("RetryableFirstTurnFailure(%s, odea) = false, want true", kind)
		}
		if RetryableFirstTurnFailure(kind, ChoiceRequester) {
			t.Errorf("RetryableFirstTurnFailure(%s, requester) = true, want false", kind)
		}
	}
	if RetryableFirstTurnFailure(apiv3.TurnFailureOther, ChoiceOdea) {
		t.Error("RetryableFirstTurnFailure(other, odea) = true, want false")
	}
}

func TestTriedExcludes(t *testing.T) {
	// A quota failure excludes the whole account.
	tried := AppendTried(nil, 7, "grok-4.7", false)
	if !TriedExcludes(tried, 7, "grok-4.7") || !TriedExcludes(tried, 7, "other-model") {
		t.Error("an account-level entry must exclude every model of the account")
	}
	if TriedExcludes(tried, 8, "grok-4.7") {
		t.Error("another account must stay eligible")
	}
	// A model_gone failure excludes only its model: the account may serve another.
	tried = AppendTried(nil, 7, "grok-4.7", true)
	if !TriedExcludes(tried, 7, "grok-4.7") {
		t.Error("the gone model must be excluded")
	}
	if TriedExcludes(tried, 7, "grok-4.8") {
		t.Error("another model of the same account must stay eligible after model_gone")
	}
}

func TestTriedOfParamsRoundTrip(t *testing.T) {
	params := []byte(`{"tool":"grok","tried":[{"account":7},{"account":9,"model":"claude-haiku-5-5"}]}`)
	tried := TriedOfParams(params)
	if len(tried) != 2 || tried[0].Account != 7 || tried[0].Model != "" || tried[1].Account != 9 || tried[1].Model != "claude-haiku-5-5" {
		t.Fatalf("TriedOfParams = %+v", tried)
	}
	next := AppendTried(tried, 7, "grok-4.7", true)
	if len(next) != 3 || next[2].Model != "grok-4.7" {
		t.Fatalf("AppendTried = %+v", next)
	}
	if got := TriedOfParams([]byte(`{"tool":"grok"}`)); len(got) != 0 {
		t.Errorf("TriedOfParams without tried = %+v, want none", got)
	}
}

func TestFilterAccountsForTried(t *testing.T) {
	accounts := []ToolAccount{{ID: 9, Provider: "xai"}, {ID: 48427, Provider: "xai"}, {ID: 3, Provider: "openai"}}
	// The incident: Grok failed on account 48427 — account 9 of the same provider stays.
	got := FilterAccountsForTried(accounts, []TriedAttempt{{Account: 48427}})
	if len(got) != 2 || got[0].ID != 9 || got[1].ID != 3 {
		t.Fatalf("FilterAccountsForTried = %+v, want accounts 9 and 3", got)
	}
	// model_gone keeps its account.
	got = FilterAccountsForTried(accounts, []TriedAttempt{{Account: 48427, Model: "grok-4.7"}})
	if len(got) != 3 {
		t.Fatalf("model_gone must keep the account, got %+v", got)
	}
}

func TestFilterInstallationsForTried(t *testing.T) {
	insts := []Installation{{
		ID: 1, Tool: "grok",
		Accounts: []InstallationAccount{
			{ToolAccountID: 9, Models: []byte(`["grok-4.7","grok-4.8"]`)},
			{ToolAccountID: 48427, Models: []byte(`["grok-4.7"]`)},
		},
	}}
	// Account-level: the whole link to 48427 goes, account 9 keeps both models.
	got := FilterInstallationsForTried(insts, []TriedAttempt{{Account: 48427}})
	if len(got[0].Accounts) != 1 || got[0].Accounts[0].ToolAccountID != 9 {
		t.Fatalf("account-level exclusion = %+v, want only account 9", got[0].Accounts)
	}
	var models []string
	if err := json.Unmarshal(got[0].Accounts[0].Models, &models); err != nil || len(models) != 2 {
		t.Fatalf("account 9 models = %s (%v)", got[0].Accounts[0].Models, err)
	}
	// model_gone: only grok-4.7 is removed from 48427's list, the account stays.
	got = FilterInstallationsForTried(insts, []TriedAttempt{{Account: 48427, Model: "grok-4.7"}})
	if len(got[0].Accounts) != 2 {
		t.Fatalf("model_gone must keep the account link, got %+v", got[0].Accounts)
	}
	var m2 []string
	if err := json.Unmarshal(got[0].Accounts[1].Models, &m2); err != nil || len(m2) != 0 {
		t.Fatalf("48427 models after model_gone on grok-4.7 = %s, want empty list", got[0].Accounts[1].Models)
	}
	// Every link of the installation tried: it leaves the snapshot entirely.
	got = FilterInstallationsForTried(insts, []TriedAttempt{{Account: 9}, {Account: 48427}})
	if len(got) != 0 {
		t.Fatalf("all links tried: the installation must leave the snapshot, got %+v", got)
	}
}

func TestFilterModelsForTried(t *testing.T) {
	accounts := []ToolAccount{{ID: 8, Provider: "google"}, {ID: 9, Provider: "xai"}, {ID: 48427, Provider: "xai"}}
	models := []AvailableModel{
		{ID: "gemini-4-hydrogen-medium", Account: "google", Tool: "gemini"},
		{ID: "grok-4.7", Account: "xai", Tool: "grok"},
	}
	grokBoth := []Installation{{ID: 1, Tool: "grok", Accounts: []InstallationAccount{
		{ToolAccountID: 9, Models: []byte(`["grok-4.7"]`)},
		{ToolAccountID: 48427, Models: []byte(`["grok-4.7"]`)},
	}}}
	grokOnly48427 := []Installation{{ID: 1, Tool: "grok", Accounts: []InstallationAccount{
		{ToolAccountID: 48427, Models: []byte(`["grok-4.7"]`)},
	}}}
	geminiInst := []Installation{{ID: 2, Tool: "gemini", Accounts: []InstallationAccount{
		{ToolAccountID: 8, Models: []byte(`["gemini-4-hydrogen-medium"]`)},
	}}}
	all := append(append([]Installation{}, grokBoth...), geminiInst...)

	// Account 8 tried: google's only link is gone, its model goes; xai keeps grok.
	got := FilterModelsForTried(models, accounts, FilterInstallationsForTried(all, []TriedAttempt{{Account: 8}}), []TriedAttempt{{Account: 8}})
	if len(got) != 1 || got[0].ID != "grok-4.7" {
		t.Fatalf("account 8 tried = %+v, want grok-4.7 only", got)
	}
	// The PO's case: the machine's grok installation is linked to 48427 only, and
	// 48427 failed — account 9 exists but no installation of this machine uses it,
	// so grok is not a candidate even though the account exists.
	got = FilterModelsForTried(models, accounts, FilterInstallationsForTried(append(grokOnly48427, geminiInst...), []TriedAttempt{{Account: 48427}}), []TriedAttempt{{Account: 48427}})
	if len(got) != 1 || got[0].ID != "gemini-4-hydrogen-medium" {
		t.Fatalf("unlinked remaining account must not keep the model = %+v, want gemini only", got)
	}
	// model_gone on (48427, grok-4.7) with account 9 linked: the model stays.
	got = FilterModelsForTried(models, accounts, FilterInstallationsForTried(all, []TriedAttempt{{Account: 48427, Model: "grok-4.7"}}), []TriedAttempt{{Account: 48427, Model: "grok-4.7"}})
	if len(got) != 2 {
		t.Fatalf("model_gone with another linked account must keep the model, got %+v", got)
	}
}

func TestRefusalsHelpers(t *testing.T) {
	params := []byte(`{"provider":"openrouter","refusals":[{"provider":"grok","label":"Grok free","cause":"quota exhausted"}]}`)
	list := RefusalsOfParams(params)
	if len(list) != 1 || list[0].Provider != "grok" || list[0].Cause != "quota exhausted" {
		t.Fatalf("RefusalsOfParams = %+v", list)
	}
	list = AppendRefusal(list, "openrouter", "", "network")
	if got := FormatRefusalList(list); got != "Grok free refused: quota exhausted, openrouter refused: network" {
		t.Errorf("FormatRefusalList = %q", got)
	}
	if got := FormatChainStart("openrouter", list); got != "started with openrouter; Grok free refused: quota exhausted, openrouter refused: network" {
		t.Errorf("FormatChainStart = %q", got)
	}
	if got := RefusalsOfParams([]byte(`{"provider":"grok"}`)); len(got) != 0 {
		t.Errorf("RefusalsOfParams without refusals = %+v, want none", got)
	}
}

func TestChainBusyRefusal(t *testing.T) {
	act := Action{ID: 42, Parameters: []byte(`{"tool":"grok","model":"grok-4.7"}`)}
	ref := ChainBusyRefusal(act, "Builder")
	if ref == nil || ref.HTTPStatus() != 409 || ref.Code != apiv3.CodeLaunchChainRunning {
		t.Fatalf("ChainBusyRefusal = %+v, want a 409 launch_chain_running", ref)
	}
	if !strings.Contains(ref.Why, "Builder") || !strings.Contains(ref.Why, "#42") || !strings.Contains(ref.Why, "grok/grok-4.7") {
		t.Errorf("why must name the role, the launch and what it is trying: %q", ref.Why)
	}
	if !strings.Contains(ref.WhatToDo, "confirm_running=true") || !strings.Contains(ref.WhatToDo, "--confirm-running") {
		t.Errorf("what_to_do must name the confirmation flag: %q", ref.WhatToDo)
	}
	// No role and no selection: the refusal still says what is known.
	ref2 := ChainBusyRefusal(Action{ID: 7}, "")
	if !strings.Contains(ref2.Why, "this role") || !strings.Contains(ref2.Why, "#7") {
		t.Errorf("why without role: %q", ref2.Why)
	}
}

func TestFirstTurnOverAndChainAlive(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	// The first turn is over as soon as the session wrote a message OR recorded
	// a token request — some tools never record the latter.
	if !FirstTurnOver(true, 0) {
		t.Errorf("written, no tokens: first turn must be over")
	}
	if !FirstTurnOver(false, 3) {
		t.Errorf("tokens, nothing written: first turn must be over")
	}
	if FirstTurnOver(false, 0) {
		t.Errorf("neither: first turn is not over")
	}
	// Without a finished first turn, the chain dies ChainAliveMaxAge after the start.
	started := now.Add(-ChainAliveMaxAge).Add(time.Second) // 9m59s ago
	if !ChainAlive(false, started, now) {
		t.Errorf("9m59s old, first turn not over: the chain must still be alive")
	}
	if ChainAlive(false, now.Add(-ChainAliveMaxAge), now) {
		t.Errorf("exactly ChainAliveMaxAge old: the chain is no longer alive")
	}
	if ChainAlive(true, started, now) {
		t.Errorf("first turn over: the chain is not alive however young")
	}
}

func TestChainRetryTargetAllowed(t *testing.T) {
	tried := []TriedAttempt{{Account: 7}, {Account: 48427, Model: "grok-4.7"}}
	if ChainRetryTargetAllowed(nil, tried) {
		t.Errorf("no target account: not allowed")
	}
	zero := int64(0)
	if ChainRetryTargetAllowed(&zero, tried) {
		t.Errorf("account 0: not allowed")
	}
	a7 := int64(7)
	if ChainRetryTargetAllowed(&a7, tried) {
		t.Errorf("account 7 is tried: not allowed")
	}
	// model_gone on 48427 excludes only that model, the account itself may be retried.
	a48 := int64(48427)
	if !ChainRetryTargetAllowed(&a48, tried) {
		t.Errorf("account 48427 with only grok-4.7 tried: the account itself is allowed")
	}
	a8 := int64(8)
	if !ChainRetryTargetAllowed(&a8, tried) {
		t.Errorf("account 8, never tried: allowed")
	}
}

func TestNoChainCandidateLeft(t *testing.T) {
	ref := NoChainCandidateLeft("Builder")
	if ref == nil || ref.Code != apiv3.CodeNoChainCandidate || ref.HTTPStatus() != 409 {
		t.Fatalf("NoChainCandidateLeft = %+v, want 409 no_chain_candidate", ref)
	}
	if !strings.Contains(ref.Why, "Builder") {
		t.Errorf("why must name the role: %q", ref.Why)
	}
}
