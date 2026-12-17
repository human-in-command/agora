package domain

import (
	"encoding/json"
	"testing"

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
}

func TestFilterModelsForTried(t *testing.T) {
	accounts := []ToolAccount{{ID: 8, Provider: "google"}, {ID: 9, Provider: "xai"}, {ID: 48427, Provider: "xai"}}
	models := []AvailableModel{
		{ID: "gemini-4-hydrogen-medium", Account: "google", Tool: "gemini"},
		{ID: "grok-4.7", Account: "xai", Tool: "grok"},
	}
	// Account 8 tried: google has no account left, its model goes; xai keeps grok
	// (account 9 was not tried).
	got := FilterModelsForTried(models, accounts, []TriedAttempt{{Account: 8}})
	if len(got) != 1 || got[0].ID != "grok-4.7" {
		t.Fatalf("FilterModelsForTried(account 8 tried) = %+v, want grok-4.7 only", got)
	}
	// model_gone on (48427, grok-4.7): account 9 still serves grok-4.7, the model stays.
	got = FilterModelsForTried(models, accounts, []TriedAttempt{{Account: 48427, Model: "grok-4.7"}})
	if len(got) != 2 {
		t.Fatalf("model_gone with another account left must keep the model, got %+v", got)
	}
	// model_gone on the only account of the provider: the model goes.
	got = FilterModelsForTried(models, []ToolAccount{{ID: 8, Provider: "google"}}, []TriedAttempt{{Account: 8, Model: "gemini-4-hydrogen-medium"}})
	if len(got) != 0 {
		t.Fatalf("the model tried on its only account must go, got %+v", got)
	}
}
