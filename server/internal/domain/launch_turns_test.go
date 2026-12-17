package domain

import (
	"testing"
	"time"
)

// GH #970: within the free family, the subscriptions without a reading take turns —
// the one launched least recently comes first, a never-launched one first of all —
// and the ones with a reading follow, as before, by the room left.

func turnsTestArbiter() Arbiter {
	arb := NewDefaultArbiter()
	arb.AccountTiers = map[string]BillingTier{
		"local":      BillingTierLocal,
		"kilo":       BillingTierFree,
		"opencode":   BillingTierFree,
		"requesty":   BillingTierFree,
		"openrouter": BillingTierFree,
		"anthropic":  BillingTierPaid,
	}
	return arb
}

func turnsRequireAccount(t *testing.T, c *ArbitrationChoice, account string) {
	t.Helper()
	if c == nil || c.Model.Account != account {
		t.Fatalf("want %s, got %+v", account, c)
	}
}

func TestTurnsBeforeOrdersByTheLastLaunch(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	recent, older := now.Add(-time.Hour), now.Add(-24*time.Hour)
	// A never-launched subscription comes first of all.
	if turnsBefore(time.Time{}, older) >= 0 || turnsBefore(time.Time{}, time.Time{}) != 0 {
		t.Fatal("a never-launched subscription must come first")
	}
	// The least recently launched comes first; equal dates keep the order of the list.
	if turnsBefore(older, recent) >= 0 || turnsBefore(recent, older) <= 0 || turnsBefore(older, older) != 0 {
		t.Fatal("the least recently launched must come first")
	}
}

func TestLastLaunchByProviderKeepsTheLatest(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	got := LastLaunchByProvider([]ProviderLastLaunch{
		{Provider: "  OpenRouter ", At: now.Add(-2 * time.Hour)},
		{Provider: "openrouter", At: now.Add(-time.Hour)},
		{Provider: "", At: now},
	})
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (no empty provider)", len(got))
	}
	if !got["openrouter"].Equal(now.Add(-time.Hour)) {
		t.Fatalf("last launch of openrouter = %v, want the latest", got["openrouter"])
	}
}

func TestFreeSubscriptionsWithoutAReadingTakeTurns(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	local := AvailableModel{ID: "local-qwen", Rank: StandardRank, Account: "local", Tool: "opencode"}
	kiloFree := AvailableModel{ID: "kilo-free", Rank: StandardRank, Account: "kilo", Tool: "opencode"}
	zenFree := AvailableModel{ID: "zen-free", Rank: StandardRank, Account: "opencode", Tool: "opencode"}
	routerFree := AvailableModel{ID: "or-free", Rank: StandardRank, Account: "openrouter", Tool: "opencode"}
	paid := AvailableModel{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"}
	models := []AvailableModel{paid, routerFree, zenFree, kiloFree, local}
	// openrouter carries a reading; the others do not.
	quotas := map[string]QuotaAccount{
		"openrouter": {Provider: "openrouter", Quotas: map[string]float64{"day": 10}, Now: now},
	}
	arb := turnsTestArbiter()

	// 1. Local, available, wins over every free and paid.
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "local")

	// 2. The free subscription never launched takes the turn first, before the one
	// launched recently, the one with a reading, and the paid one.
	arb.LocalUnavailable["local"] = "local_full"
	arb.LastLaunch = map[string]time.Time{"opencode": now}
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "kilo")

	// 3. Both launched: the least recently launched comes first, and the turn
	// rotates once it has been taken.
	arb.LastLaunch["kilo"] = now.Add(-2 * time.Hour)
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "kilo")
	arb.LastLaunch["kilo"] = now
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "opencode")

	// 4. A subscription that refused stays aside until its pause ends: the turn
	// goes to the next one, and the one with a reading still follows.
	arb.QuotaPaused["opencode"] = true
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "kilo")
	delete(arb.QuotaPaused, "opencode")

	// 5. When no free subscription remains (local full, the two unread paused,
	// the measured one paused too), the paid one comes last.
	arb.QuotaPaused["kilo"] = true
	arb.QuotaPaused["opencode"] = true
	arb.QuotaPaused["openrouter"] = true
	turnsRequireAccount(t, arb.Choose(models, quotas, StandardRank, nil), "anthropic")
}

func TestThreeEqualFreeCandidatesKeepAConsistentOrder(t *testing.T) {
	kiloFree := AvailableModel{ID: "kilo-free", Rank: StandardRank, Account: "kilo", Tool: "opencode"}
	zenFree := AvailableModel{ID: "zen-free", Rank: StandardRank, Account: "opencode", Tool: "opencode"}
	reqFree := AvailableModel{ID: "req-free", Rank: StandardRank, Account: "requesty", Tool: "opencode"}
	models := []AvailableModel{reqFree, zenFree, kiloFree}
	arb := turnsTestArbiter()
	// Three equal candidates: same tier, no reading, no launch recorded. The sort
	// says the same answer every time, the native provider of the family first.
	want := arb.Choose(models, nil, StandardRank, nil)
	if want == nil || want.Model.Account != "opencode" {
		t.Fatalf("want the native provider of the family (opencode), got %+v", want)
	}
	for i := 0; i < 3; i++ {
		if got := arb.Choose(models, nil, StandardRank, nil); got == nil || got.Model.Account != want.Model.Account {
			t.Fatalf("sort %d: want %s, got %+v", i, want.Model.Account, got)
		}
	}
}

func TestLevelCandidatesShowTheOrderOfTheChoice(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	kiloFree := AvailableModel{ID: "kilo-free", Rank: StandardRank, Account: "kilo", Tool: "opencode"}
	zenFree := AvailableModel{ID: "zen-free", Rank: StandardRank, Account: "opencode", Tool: "opencode"}
	routerFree := AvailableModel{ID: "or-free", Rank: StandardRank, Account: "openrouter", Tool: "opencode"}
	models := []AvailableModel{routerFree, zenFree, kiloFree}
	quotas := map[string]QuotaAccount{
		"openrouter": {Provider: "openrouter", Quotas: map[string]float64{"day": 10}, Now: now},
	}
	arb := turnsTestArbiter()
	arb.LastLaunch = map[string]time.Time{"opencode": now.Add(-time.Hour), "kilo": now}

	// The first eligible candidate of the levels view is the choice itself (#970).
	choice := arb.Choose(models, quotas, StandardRank, nil)
	if choice == nil {
		t.Fatal("want a choice")
	}
	got := arb.EvaluateLevelCandidates(models, nil, nil, quotas, StandardRank, choice, nil)
	first := ""
	for _, c := range got {
		if c.Eligible {
			first = c.Provider
			break
		}
	}
	if first != choice.Model.Account {
		t.Fatalf("the view leads with %s, the choice took %s", first, choice.Model.Account)
	}
}
