package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The typed quotas/forecast/account-action responses must reproduce the exact
// JSON contract of the previous untyped literals: same keys, nulls for nullable
// fields, [] (never null) for the list fields.
func TestUIQuotasJSONContract(t *testing.T) {
	empty := uiQuotasResponse{ToolAccounts: make([]uiQuotaAccountItem, 0)}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty quotas: %v", err)
	}
	body := string(raw)
	for _, want := range []string{`"tool_accounts":[]`, `"now":""`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}

	acc := uiQuotaAccountItem{
		ID: 5, Provider: "zai", ProviderLabel: "Z.AI", Label: "GLM", Type: "subscription",
		BillingTier: "paid", DetectedBillingTier: "paid", EffectiveBillingTier: "paid",
		Machines: make([]uiQuotaMachineItem, 0),
		Quotas:   make([]uiQuotaWindowItem, 0),
		Windows:  make([]uiQuotaWindowItem, 0),
		ZDR:      "none",
	}
	acc.Quotas = append(acc.Quotas, uiQuotaWindowItem{
		Scope: "", Window: "week", Utilization: new(float64), Unit: "percent",
		Official: true, MeasuredAt: "2026-12-15T20:00:00Z", Source: "connector", Reliability: "official",
	})
	rawAcc, _ := json.Marshal(acc)
	accBody := string(rawAcc)
	for _, want := range []string{
		`"billing_tier_override":null`, `"billing_tier_override_at":null`,
		`"preferred_tool":null`, `"plan":null`, `"machines":[]`, `"quotas":[{"scope":"","window":"week"`,
		`"resets_at":null`, `"machine":""`, `"zdr":"none"`, `"supervised":false`,
		`"quota_readable":{"state":"","code":null,"reason":null}`,
		`"retry_at":null`, `"retry_attempt":0`, `"retry_reason":null`,
		`"usage_24h":{"tokens":0`, `"usage_7d":{"tokens":0`,
	} {
		if !strings.Contains(accBody, want) {
			t.Fatalf("missing %s in %s", want, accBody)
		}
	}

	fc := uiQuotasForecastResponse{Quotas: make([]uiQuotasForecastItem, 0)}
	rawFc, _ := json.Marshal(fc)
	if !strings.Contains(string(rawFc), `"quotas":[]`) {
		t.Fatalf("empty forecast: %s", rawFc)
	}
	fullAt := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	filled := uiQuotasForecastItem{
		ToolAccountID: 5, Scope: "", Window: "week",
		Readings: [][2]any{{1765838400, 42.5}},
		Gaps:     [][2]int64{{1765752000, 1765838400}},
		Forecast: &uiQuotaForecast{
			Verdict: "likely_holds", FullAt: timeToStr(&fullAt),
			RecentPace: 1.2, UsualPace: 0.8, Points: [][4]any{{1765838400, 40.0, 45.0, 50.0}},
		},
	}
	rawF, _ := json.Marshal(filled)
	fBody := string(rawF)
	for _, want := range []string{
		`"starts_at":null`, `"readings":[[1765838400,42.5]]`,
		`"gaps":[[1765752000,1765838400]]`,
		`"forecast":{"verdict":"likely_holds"`, `"full_earliest":null`, `"full_latest":null`,
	} {
		if !strings.Contains(fBody, want) {
			t.Fatalf("missing %s in %s", want, fBody)
		}
	}

	// Tool-account action responses keep their exact key sets.
	rawA, _ := json.Marshal(uiAttachToolAccountResponse{
		OK: true, Attached: true, Machine: "host-a", ToolAccountID: 2, AccountID: 1, AttachedTo: 2,
	})
	if !strings.Contains(string(rawA), `"attached_to":2`) {
		t.Fatalf("attach: %s", rawA)
	}
	rawB, _ := json.Marshal(uiSetBillingTierResponse{
		AccountID: 1, BillingTier: "free", DetectedBillingTier: "paid",
		EffectiveBillingTier: "free",
	})
	if !strings.Contains(string(rawB), `"billing_tier_override":null`) ||
		!strings.Contains(string(rawB), `"detected_billing_tier":"paid"`) {
		t.Fatalf("billing tier: %s", rawB)
	}
	rawS, _ := json.Marshal(uiSetSuspendedResponse{AccountID: 1, Provider: "zai", Suspended: true})
	if !strings.Contains(string(rawS), `"suspended":true`) {
		t.Fatalf("suspended: %s", rawS)
	}
}

func timeToStr(t *time.Time) *string {
	v := t.UTC().Format(time.RFC3339Nano)
	return &v
}
