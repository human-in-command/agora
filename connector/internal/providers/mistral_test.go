package providers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

func TestDotEnvValue(t *testing.T) {
	env := `
# comment
OTHER=foo
export MISTRAL_API_KEY="secret-mistral-value"
QUOTED='single-val'
UNQUOTED=plain-val # inline comment
`
	if got := DotEnvValue(env, "MISTRAL_API_KEY"); got != "secret-mistral-value" {
		t.Fatalf("got %q", got)
	}
	if got := DotEnvValue(env, "QUOTED"); got != "single-val" {
		t.Fatalf("got %q", got)
	}
	if got := DotEnvValue(env, "UNQUOTED"); got != "plain-val" {
		t.Fatalf("got %q", got)
	}
	if got := DotEnvValue(env, "MISSING"); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestVibeConfigAPIKeyEnvVar(t *testing.T) {
	conf := `
active_model = "mistral-large-4-0"

[[providers]]
name = "llamacpp"
api_base = "http://127.0.0.1:8080/v1"
api_key_env_var = ""

[[providers]]
name = "mistral"
api_base = "https://api.mistral.ai/v1"
api_key_env_var = "CUSTOM_MISTRAL_KEY"
`
	if got := VibeConfigAPIKeyEnvVar(conf); got != "CUSTOM_MISTRAL_KEY" {
		t.Fatalf("got %q", got)
	}
	if got := VibeConfigAPIKeyEnvVar(`active_model = "mistral-medium-3.5"`); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestMistralNoCredentialDeclaresNothing(t *testing.T) {
	tmp := t.TempDir()
	m := &Mistral{conf: nil, home: tmp, getenv: func(string) string { return "" }}
	accs, err := m.MachineAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accs) != 0 {
		t.Fatalf("expected no account without credential, got %+v", accs)
	}
}

func TestMistralVibeWithoutKeyIsSaidNotDeclared(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".vibe"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := &Mistral{conf: nil, home: tmp, getenv: func(string) string { return "" }}
	accs, err := m.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("accounts=%+v err=%v", accs, err)
	}
	if id := m.Identifier(accs[0]); id != "" {
		t.Fatalf("an account without a readable key must have no identity, got %q", id)
	}
	if !strings.Contains(accs[0].Label, "MISTRAL_API_KEY") || !strings.Contains(accs[0].Label, ".env") {
		t.Fatalf("the label must name the places looked at: %q", accs[0].Label)
	}
}

func TestMistralAccountFromDotEnvAndNeverLeaksKey(t *testing.T) {
	tmp := t.TempDir()
	vibeDir := filepath.Join(tmp, ".vibe")
	if err := os.MkdirAll(vibeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawKey := "mistral-test-secret-0123456789abcdef"
	if err := os.WriteFile(filepath.Join(vibeDir, ".env"), []byte("MISTRAL_API_KEY=\""+rawKey+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Mistral{conf: nil, home: tmp, getenv: func(string) string { return "" }}
	accs, err := m.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("accounts=%+v err=%v", accs, err)
	}
	id := m.Identifier(accs[0])
	if !strings.HasPrefix(id, "mistral:key:") || len(id) != len("mistral:key:")+16 {
		t.Fatalf("unexpected identifier: %q", id)
	}
	if strings.Contains(id, rawKey) || strings.Contains(id, rawKey[:8]) {
		t.Fatalf("identifier leaks key: %q", id)
	}
	if accs[0].Provider != "mistral" || len(accs[0].Tools) != 1 || accs[0].Tools[0] != "vibe" {
		t.Fatalf("unexpected account: %+v", accs[0])
	}
}

func TestMistralAccountFromKeyFileAndEnvOverride(t *testing.T) {
	tmp := t.TempDir()
	keyPath := filepath.Join(tmp, "mistral.key")
	if err := os.WriteFile(keyPath, []byte("file-key-alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mFile := &Mistral{
		conf:   pyjson.O("cle_fichier", keyPath, "libelle", "Mistral Perso"),
		home:   tmp,
		getenv: func(string) string { return "env-key-beta" },
	}
	mEnv := &Mistral{
		conf: nil,
		home: tmp,
		getenv: func(k string) string {
			if k == "MISTRAL_API_KEY" {
				return "env-key-beta"
			}
			return ""
		},
	}
	a1, err := mFile.MachineAccounts()
	if err != nil || len(a1) != 1 || a1[0].Label != "Mistral Perso" {
		t.Fatalf("file account: %+v %v", a1, err)
	}
	a2, err := mEnv.MachineAccounts()
	if err != nil || len(a2) != 1 {
		t.Fatalf("env account: %+v %v", a2, err)
	}
	if mFile.Identifier(a1[0]) == mEnv.Identifier(a2[0]) {
		t.Fatal("distinct keys produced the same identifier")
	}
}

func TestMistralQuotasNormal(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 25, "windows": [{"name": "month", "usage_percentage": 25, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err != nil || q == nil {
		t.Fatalf("unexpected error: %v, q=%+v", err, q)
	}
	if len(q.Windows) != 1 {
		t.Fatalf("expected 1 window, got %d: %+v", len(q.Windows), q.Windows)
	}
	w := q.Windows[0]
	if w.Window != "month" || w.Utilization != 25 || w.ResetAt != "2027-01-01T00:00:00Z" {
		t.Fatalf("window mismatch: %+v", w)
	}
	if q.Plan != "free" {
		t.Fatalf("expected plan free, got %q", q.Plan)
	}
	if q.Reliability != contract.Observed {
		t.Fatalf("expected reliability observed, got %q", q.Reliability)
	}
}

func TestMistralQuotasMultipleWindows(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 50, "windows": [{"name": "month", "usage_percentage": 50, "resets_at": "2027-01-01T00:00:00Z"}, {"name": "day", "usage_percentage": 25, "resets_at": "2026-12-02T00:00:00Z"}, {"name": "week", "usage_percentage": 40, "resets_at": "2026-12-07T00:00:00Z"}, {"name": "5h", "usage_percentage": 10, "resets_at": "2026-12-01T17:00:00Z"}]}}`)
	sub := []byte(`{"plan_name": "PRO", "payg_enabled": true, "vibe_payg_enabled": true}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Windows) != 4 {
		t.Fatalf("expected 4 windows, got %d: %+v", len(q.Windows), q.Windows)
	}
	names := map[string]bool{}
	for _, w := range q.Windows {
		names[w.Window] = true
		if w.Utilization < 0 || w.Utilization > 100 {
			t.Fatalf("utilization out of range: %+v", w)
		}
	}
	for _, n := range []string{"month", "day", "week", "5h"} {
		if !names[n] {
			t.Fatalf("missing window %q", n)
		}
	}
	if q.Plan != "" {
		t.Fatalf("expected no plan for PRO with payg, got %q", q.Plan)
	}
}

func TestMistralQuotasUnknownWindowSkipped(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 50, "windows": [{"name": "month", "usage_percentage": 50, "resets_at": "2027-01-01T00:00:00Z"}, {"name": "quarter", "usage_percentage": 30, "resets_at": "2027-04-01T00:00:00Z"}]}}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Windows) != 1 {
		t.Fatalf("expected 1 window (month only), got %d: %+v", len(q.Windows), q.Windows)
	}
	if q.Windows[0].Window != "month" {
		t.Fatalf("expected month window, got %q", q.Windows[0].Window)
	}
}

func TestMistralQuotasZeroAllowanceUnmeasured(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 0, "usage_percentage": 0, "windows": [{"name": "month", "usage_percentage": 0, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err == nil || q != nil {
		t.Fatalf("expected error for zero initial_budget, got q=%+v err=%v", q, err)
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadUnmeasured {
		t.Fatalf("expected Failure with unmeasured code, got %v", err)
	}
}

func TestMistralQuotasMissingBudgetUnmeasured(t *testing.T) {
	budget := []byte(`{"vibe_budget": null}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err == nil || q != nil {
		t.Fatalf("expected error for missing vibe_budget, got q=%+v err=%v", q, err)
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadUnmeasured {
		t.Fatalf("expected Failure with unmeasured code, got %v", err)
	}
}

func TestMistralQuotasEmptyWindowsUnmeasured(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 50, "windows": []}}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err == nil || q != nil {
		t.Fatalf("expected error for empty windows, got q=%+v err=%v", q, err)
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadUnmeasured {
		t.Fatalf("expected Failure with unmeasured code, got %v", err)
	}
}

func TestMistralQuotasInvalidJSONReadFailed(t *testing.T) {
	budget := []byte(`{invalid json}`)
	sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	q, err := MistralQuotas(budget, nil, sub, nil)
	if err == nil || q != nil {
		t.Fatalf("expected error for invalid JSON, got q=%+v err=%v", q, err)
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadReadFailed {
		t.Fatalf("expected Failure with read_failed code, got %v", err)
	}
}

func TestMistralQuotasClampUtilization(t *testing.T) {
	tests := []struct {
		name      string
		usage     float64
		wantClamp float64
	}{
		{"negative", -10, 0},
		{"zero", 0, 0},
		{"normal", 50.5, 50.5},
		{"over100", 150, 100},
		{"exact100", 100, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": ` + fmt.Sprintf("%g", tt.usage) + `, "windows": [{"name": "month", "usage_percentage": ` + fmt.Sprintf("%g", tt.usage) + `, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
			sub := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
			q, err := MistralQuotas(budget, nil, sub, nil)
			if err != nil {
				t.Fatal(err)
			}
			if q.Windows[0].Utilization != tt.wantClamp {
				t.Fatalf("expected utilization %g, got %g", tt.wantClamp, q.Windows[0].Utilization)
			}
		})
	}
}

func TestMistralQuotasSubscriptionFailureKeepsBudget(t *testing.T) {
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 25, "windows": [{"name": "month", "usage_percentage": 25, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
	subErr := &contract.Failure{Reason: "Mistral /v1/billing/subscription: HTTP 500", Code: apiv3.QuotaReadReadFailed}
	q, err := MistralQuotas(budget, nil, nil, subErr)
	if err != nil {
		t.Fatalf("budget should succeed despite subscription failure: %v", err)
	}
	if len(q.Windows) != 1 || q.Windows[0].Window != "month" {
		t.Fatalf("budget windows lost: %+v", q.Windows)
	}
	if q.Plan != "" {
		t.Fatalf("expected no plan when subscription fails, got %q", q.Plan)
	}
}

func TestMistralQuotasBudgetAuthFailed(t *testing.T) {
	budgetErr := &contract.Failure{Reason: "Mistral /v1/billing/budget: HTTP 401", Code: apiv3.QuotaReadAuthFailed}
	_, err := MistralQuotas(nil, budgetErr, nil, nil)
	if err == nil {
		t.Fatal("expected error for auth_failed")
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadAuthFailed {
		t.Fatalf("expected Failure with auth_failed code, got %v", err)
	}
}

func TestMistralQuotasBudgetRateLimited(t *testing.T) {
	budgetErr := &contract.Failure{Reason: "Mistral /v1/billing/budget: HTTP 429", Code: apiv3.QuotaReadRateLimited}
	_, err := MistralQuotas(nil, budgetErr, nil, nil)
	if err == nil {
		t.Fatal("expected error for rate_limited")
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadRateLimited {
		t.Fatalf("expected Failure with rate_limited code, got %v", err)
	}
}

func TestMistralQuotasBudgetNoEndpoint(t *testing.T) {
	budgetErr := &contract.Failure{Reason: "Mistral /v1/billing/budget: HTTP 404", Code: apiv3.QuotaReadNoEndpoint}
	_, err := MistralQuotas(nil, budgetErr, nil, nil)
	if err == nil {
		t.Fatal("expected error for no_endpoint")
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadNoEndpoint {
		t.Fatalf("expected Failure with no_endpoint code, got %v", err)
	}
}

func TestMistralQuotasBudgetReadFailed(t *testing.T) {
	budgetErr := &contract.Failure{Reason: "Mistral /v1/billing/budget: HTTP 502", Code: apiv3.QuotaReadReadFailed}
	_, err := MistralQuotas(nil, budgetErr, nil, nil)
	if err == nil {
		t.Fatal("expected error for read_failed")
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadReadFailed {
		t.Fatalf("expected Failure with read_failed code, got %v", err)
	}
}

func TestMistralQuotasPlanDetection(t *testing.T) {
	tests := []struct {
		name     string
		subBody  []byte
		wantPlan string
	}{
		{"FREE no payg", []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`), "free"},
		{"FREE with payg", []byte(`{"plan_name": "FREE", "payg_enabled": true, "vibe_payg_enabled": false}`), ""},
		{"FREE with vibe payg", []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": true}`), ""},
		{"PRO no payg", []byte(`{"plan_name": "PRO", "payg_enabled": false, "vibe_payg_enabled": false}`), ""},
		{"lowercase free", []byte(`{"plan_name": "free", "payg_enabled": false, "vibe_payg_enabled": false}`), "free"},
		{"empty plan", []byte(`{"plan_name": "", "payg_enabled": false, "vibe_payg_enabled": false}`), ""},
		{"missing fields", []byte(`{}`), ""},
	}
	budget := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 50, "windows": [{"name": "month", "usage_percentage": 50, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := MistralQuotas(budget, nil, tt.subBody, nil)
			if err != nil {
				t.Fatal(err)
			}
			if q.Plan != tt.wantPlan {
				t.Fatalf("expected plan %q, got %q", tt.wantPlan, q.Plan)
			}
		})
	}
}

func TestMistralReadQuotasConditionCode(t *testing.T) {
	m := &Mistral{conf: nil, home: "/nonexistent", getenv: func(string) string { return "" }}
	code := m.ReadQuotasConditionCode(contract.LocalAccount{})
	if code != apiv3.QuotaReadAuthFailed {
		t.Fatalf("expected auth_failed, got %q", code)
	}
}

func TestMistralImplementsReadsQuotas(t *testing.T) {
	var _ contract.ReadsQuotas = (*Mistral)(nil)
	var _ contract.ReadsQuotasWithCode = (*Mistral)(nil)
}

func TestMistralReadQuotasCacheAndNoKeyLeak(t *testing.T) {
	budgetBody := []byte(`{"vibe_budget": {"initial_budget": 10, "usage_percentage": 50, "windows": [{"name": "month", "usage_percentage": 50, "resets_at": "2027-01-01T00:00:00Z"}]}}`)
	subBody := []byte(`{"plan_name": "FREE", "payg_enabled": false, "vibe_payg_enabled": false}`)
	tmp := t.TempDir()
	keyPath := filepath.Join(tmp, "mistral.key")
	if err := os.WriteFile(keyPath, []byte("test-secret-key-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fetchCalls := 0
	m := &Mistral{
		conf:   pyjson.O("cle_fichier", keyPath),
		home:   tmp,
		getenv: func(string) string { return "" },
		fetch: func(url, what, key string) ([]byte, error) {
			fetchCalls++
			if strings.Contains(url, "budget") {
				return budgetBody, nil
			}
			return subBody, nil
		},
	}
	// First call
	q1, err := m.ReadQuotas(contract.LocalAccount{})
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if fetchCalls != 2 {
		t.Fatalf("expected 2 fetch calls (budget + subscription), got %d", fetchCalls)
	}
	if q1 == nil || len(q1.Windows) != 1 || q1.Windows[0].Utilization != 50 || q1.Plan != "free" {
		t.Fatalf("unexpected first result: %+v", q1)
	}
	// Second call within cache TTL — should not fetch again
	q2, err := m.ReadQuotas(contract.LocalAccount{})
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if fetchCalls != 2 {
		t.Fatalf("expected no additional fetch calls due to cache, got %d", fetchCalls)
	}
	if q2 == nil || q2.Windows[0].Utilization != 50 || q2.Plan != "free" {
		t.Fatalf("unexpected cached result: %+v", q2)
	}
	// Error text must not contain the key (if there was an error)
	if err != nil && strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("error leaks key: %v", err)
	}
	// Also test error case: auth failure should not leak key in error message
	mErr := &Mistral{
		conf:   pyjson.O("cle_fichier", keyPath),
		home:   tmp,
		getenv: func(string) string { return "" },
		fetch: func(url, what, key string) ([]byte, error) {
			return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral /v1/billing/%s: HTTP 401", what), Code: apiv3.QuotaReadAuthFailed}
		},
	}
	_, err = mErr.ReadQuotas(contract.LocalAccount{})
	if err == nil {
		t.Fatal("expected auth_failed error")
	}
	if strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("error leaks key: %v", err)
	}
}

func TestMistralReadQuotasAuthFailedReturnsFailure(t *testing.T) {
	m := &Mistral{
		conf:   nil,
		home:   "/nonexistent",
		getenv: func(string) string { return "" },
		fetch: func(url, what, key string) ([]byte, error) {
			return nil, &contract.Failure{Reason: "Mistral /v1/billing/budget: HTTP 401", Code: apiv3.QuotaReadAuthFailed}
		},
	}
	_, err := m.ReadQuotas(contract.LocalAccount{})
	if err == nil {
		t.Fatal("expected auth_failed error")
	}
	var cf *contract.Failure
	if !errors.As(err, &cf) || cf.Code != apiv3.QuotaReadAuthFailed {
		t.Fatalf("expected Failure with auth_failed code, got %v", err)
	}
}
