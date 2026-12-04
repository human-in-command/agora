package connector

import (
	"testing"

	"agora/connector/internal/tools/claude"
	"agora/connector/internal/tools/gemini"
)

func TestOutOfCreditSignalClaudeAndGemini(t *testing.T) {
	for _, s := range []string{
		"You've hit your limit · resets 1am",
		"rate_limit_error: too many requests",
		"HTTP 429 quota exceeded",
	} {
		if !claude.OutOfCreditSign(s) {
			t.Errorf("claude.SigneCreditEpuise(%q) = false, want true", s)
		}
	}
	if claude.OutOfCreditSign("connection reset by peer") {
		t.Errorf("faux positif claude sur erreur réseau")
	}

	for _, s := range []string{
		"RESOURCE_EXHAUSTED: Quota exceeded for quota metric",
		"status 429 rate limit",
	} {
		if !gemini.OutOfCreditSign(s) {
			t.Errorf("gemini.SigneCreditEpuise(%q) = false, want true", s)
		}
	}
	if gemini.OutOfCreditSign("context deadline exceeded") {
		t.Errorf("faux positif gemini sur timeout")
	}
}
