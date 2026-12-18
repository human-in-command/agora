package domain

import "testing"

func TestDefaultOpenCodeAccountIsAutoPickable(t *testing.T) {
	prov := ProviderOfTool("opencode")
	acc := ToolAccount{Provider: prov, Type: AccountTypeSubscription, BillingTier: DefaultAccountBillingTier(prov)}
	if !EffectiveAutoPick("", EffectiveAccountBillingTier(acc)) {
		t.Fatalf("default %q account is not eligible for automatic choice", prov)
	}
	if got := DefaultAccountBillingTier(ProviderOfTool("claude-code")); got != "" {
		t.Fatalf("a provider that needs an account got tier %q", got)
	}
}
