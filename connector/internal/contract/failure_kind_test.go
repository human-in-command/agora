package contract

import (
	"testing"

	"agora/shared/apiv3"
)

func TestClassifyFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		cause string
		want  apiv3.TurnFailureKind
	}{
		// the real sentence, model id in the middle of it — including a dotted id
		{"Not Found: The requested model demo-7b does not exist (HTTP 404)", apiv3.TurnFailureModelGone},
		{"The requested model lab/some-model does not exist", apiv3.TurnFailureModelGone},
		{"The requested model lab/some-1.1:free does not exist", apiv3.TurnFailureModelGone},
		{"Not Found: The requested model lab/some-1.1:free does not exist. Please use an exact model id as listed on the provider's page (HTTP 404)", apiv3.TurnFailureModelGone},
		{"openrouter: model_not_found", apiv3.TurnFailureModelGone},
		{"unknown model: demo-7b", apiv3.TurnFailureModelGone},
		// quoted ids and the was/is/has been forms
		{"The model `some-1.1` does not exist", apiv3.TurnFailureModelGone},
		{"The model `some-1.1` was not found", apiv3.TurnFailureModelGone},
		{"model some-1.1 was not found", apiv3.TurnFailureModelGone},
		{"model x is no longer available", apiv3.TurnFailureModelGone},
		{"model x has been retired", apiv3.TurnFailureModelGone},
		// a 404 that has nothing to do with a model must NOT be a missing model
		{"Not Found: /api/v1/files/abc123 (HTTP 404)", apiv3.TurnFailureOther},
		{"404 page not found", apiv3.TurnFailureOther},
		// "model" present but the verb is not about the model
		{"The model called a tool and the file notes was not found", apiv3.TurnFailureOther},
		{"model file not found", apiv3.TurnFailureOther},
		{"Authentication required.", apiv3.TurnFailureSignIn},
		{"HTTP 429: too many requests", apiv3.TurnFailureQuota},
		{"quota exceeded for this key", apiv3.TurnFailureQuota},
		{"connection refused", apiv3.TurnFailureNetwork},
		{"dial tcp: i/o timeout", apiv3.TurnFailureNetwork},
		{"exit status 1", apiv3.TurnFailureOther},
	}
	for _, c := range cases {
		if got := ClassifyFailure(c.cause); got != c.want {
			t.Errorf("ClassifyFailure(%q) = %q, want %q", c.cause, got, c.want)
		}
	}
}

func TestModelGoneAnchored(t *testing.T) {
	t.Parallel()
	if !ModelGone("Not Found: The requested model demo-7b does not exist … (HTTP 404)") {
		t.Fatal("the real 404 sentence, model id in the middle, must be model_gone")
	}
	if !ModelGone("Not Found: The requested model lab/some-1.1:free does not exist. Please use an exact model id as listed on the provider's page (HTTP 404)") {
		t.Fatal("a dotted model id must still match")
	}
	if ModelGone("HTTP 404: no such file /srv/page.html") {
		t.Fatal("a 404 on a file or a page is never a missing model")
	}
	if ModelGone("The model called a tool and the file notes was not found") {
		t.Fatal("the word model plus a later not-found is not a missing model")
	}
	if ModelGone("model file not found") {
		t.Fatal("a bare word after model, no auxiliary verb, is not a model id")
	}
	if !ModelGone("The model `some-1.1` does not exist") {
		t.Fatal("a backtick-quoted id must match")
	}
	if !ModelGone("model some-1.1 was not found") {
		t.Fatal("the was-form with a dotted id must match")
	}
	if !ModelGone("model x is no longer available") {
		t.Fatal("the is-form with a plain id must match")
	}
	if !ModelGone("model x has been retired") {
		t.Fatal("the has-been-form must match")
	}
	// the real stderr line of cursor-agent with an unknown model (exit 1, empty stdout)
	if !ModelGone("Cannot use this model: no-such-model-1.1. Available models: auto, …") {
		t.Fatal("cursor-agent's stderr sentence for an unknown model must be model_gone")
	}
}

func TestCutByLimit(t *testing.T) {
	for cause, want := range map[string]bool{
		"You've hit your limit · resets 5pm":  true,
		"weekly limit reached":                true,
		"insufficient credits on the account": true,
		"rate limit exceeded":                 false,
		"HTTP 429 too many requests":          false,
		"connection reset by peer":            false,
		"The requested model does not exist":  false,
	} {
		if got := CutByLimit(cause); got != want {
			t.Errorf("CutByLimit(%q) = %v, want %v", cause, got, want)
		}
	}
}
