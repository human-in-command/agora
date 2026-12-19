package app

import (
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// On a machine that has only the local model, a launch at standard does not fail: it
// falls back to the local model, which serves basic, and says why: the models of the
// level that this machine does not offer.
func TestLocalOnlyMachineFallsBackToBasicAtStandard(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	opencodeID, localID := int64(601), int64(602)
	b := &arbitrationBoard{
		now:      now,
		arb:      domain.NewDefaultArbiter(),
		accounts: map[string]domain.QuotaAccount{},
		toolAccounts: []domain.ToolAccount{
			{ID: opencodeID, Provider: "opencode", Label: "OpenCode Zen", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierFree},
			{ID: localID, Provider: "local", Label: "Local endpoint", Type: domain.AccountTypeLocal, BillingTier: domain.BillingTierLocal},
		},
	}
	b.arb.AccountTiers = domain.BillingTiersOf(b.toolAccounts)
	insts := []domain.Installation{{
		Tool:          "opencode",
		ToolAccountID: &localID,
		Capabilities:  []byte(`{"models":["ep0/qwen4-35b-a3b"]}`),
		Accounts:      []domain.InstallationAccount{{ToolAccountID: localID, Models: []byte(`["ep0/qwen4-35b-a3b"]`)}},
	}}
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(insts), b.toolAccounts)
	b.models = resolveArbitrableModelsForAccounts(insts, b.toolAccounts, nil, nil)

	if choice, _ := b.pick(domain.BasicRank); choice == nil || choice.Model.ID != "ep0/qwen4-35b-a3b" {
		t.Fatalf("basic = %+v, want the local model", choice)
	}
	choice, reason := b.pick(domain.StandardRank)
	if choice == nil || choice.Model.ID != "ep0/qwen4-35b-a3b" || reason != "fallback" {
		t.Fatalf("standard = %+v (%s), want the local model as a fallback", choice, reason)
	}
	// every standard model of the grid is listed, each as not offered here
	if !strings.Contains(choice.Unavailable, "gpt-6.1-terra (not offered on this machine)") || strings.Contains(choice.Unavailable, "qwen4") {
		t.Fatalf("the fallback does not say why: %q", choice.Unavailable)
	}
	fb := domain.NewLevelFallback(domain.StandardRank, choice.Model.Tool, choice.Model.ID, "", nil, nil, choice.Unavailable)
	if fb == nil || fb.Obtained != "basic" || fb.Requested != "standard" || fb.Reason == "" {
		t.Fatalf("level fallback = %+v, want standard requested, basic obtained, with a reason", fb)
	}
}
