package domain

import (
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
