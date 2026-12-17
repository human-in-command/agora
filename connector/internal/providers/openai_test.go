package providers

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/shared/apiv3"
)

func openAIJWT(payload string) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	return hdr + "." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}

func TestOpenAIAuthInfo(t *testing.T) {
	jwt := openAIJWT(`{"email":"User@Example.com","https://api.openai.com/auth":{"chatgpt_plan_type":"free","chatgpt_account_id":"Acc-1"}}`)
	ident, plan := OpenAIAuthInfo([]byte(`{"OPENAI_API_KEY":null,"tokens":{"id_token":"` + jwt + `","access_token":"secret-access","refresh_token":"secret-refresh"}}`))
	if ident != "openai:account:acc-1" || plan != "free" {
		t.Fatalf("got %q %q", ident, plan)
	}
	if strings.Contains(ident, "secret") {
		t.Fatal("token leaked")
	}

	// Explicit account_id wins; no plan readable.
	ident, plan = OpenAIAuthInfo([]byte(`{"tokens":{"access_token":"tok","account_id":"abc-123"}}`))
	if ident != "openai:account:abc-123" || plan != "" {
		t.Fatalf("account_id: got %q %q", ident, plan)
	}

	// Email only: hashed and stable.
	jwt = openAIJWT(`{"email":"User@Example.com"}`)
	a, _ := OpenAIAuthInfo([]byte(`{"tokens":{"id_token":"` + jwt + `","access_token":"t1"}}`))
	b, _ := OpenAIAuthInfo([]byte(`{"tokens":{"id_token":"` + jwt + `","access_token":"t2"}}`))
	if !strings.HasPrefix(a, "openai:user:") || strings.Contains(strings.ToLower(a), "example") || a != b {
		t.Fatalf("email digest: %q %q", a, b)
	}

	// API key only, no login, no identifier, malformed: refused.
	for _, raw := range []string{
		`{"OPENAI_API_KEY":"sk-secret"}`,
		`{"tokens":{"account_id":"x"}}`,
		`{"tokens":{"access_token":"opaque"}}`,
		`not json`, `{}`,
	} {
		if i, p := OpenAIAuthInfo([]byte(raw)); i != "" || p != "" {
			t.Fatalf("%s: got %q %q", raw, i, p)
		}
	}
}

func TestOpenAIMachineAccounts(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	o := &OpenAI{conf: nil, home: dir, getenv: noEnv}
	if accs, err := o.MachineAccounts(); err != nil || len(accs) != 0 {
		t.Fatalf("empty: %+v %v", accs, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	jwt := openAIJWT(`{"https://api.openai.com/auth":{"chatgpt_plan_type":"free"}}`)
	body := `{"tokens":{"id_token":"` + jwt + `","access_token":"secret","account_id":"acct9"}}`
	if err := os.WriteFile(filepath.Join(dir, ".codex", "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	accs, err := o.MachineAccounts()
	if err != nil || len(accs) != 1 {
		t.Fatalf("auth.json: %+v %v", accs, err)
	}
	a := accs[0]
	if a.Provider != "openai" || a.Label != "OpenAI (ChatGPT Free)" || a.BillingTier != "free" || len(a.Tools) != 1 || a.Tools[0] != "codex" {
		t.Fatalf("unexpected account: %+v", a)
	}
	if o.Identifier(a) != "openai:account:acct9" {
		t.Fatalf("identifier: %q", o.Identifier(a))
	}
	if _, ok := any(o).(contract.ReadsQuotas); !ok {
		t.Fatal("openai must implement ReadsQuotas")
	}
	if _, ok := o.AllMeans()["agora/account.quota.read"]; !ok {
		t.Fatal("quota capability means missing")
	}
	if o.WhyNot()["agora/account.quota.read"] != "" {
		t.Fatal("quota must not be listed in WhyNot")
	}

	// CODEX_HOME takes over the default location.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "auth.json"), []byte(`{"tokens":{"access_token":"x","account_id":"other"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	o2 := &OpenAI{conf: nil, home: dir, getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return other
		}
		return ""
	}}
	accs, _ = o2.MachineAccounts()
	if len(accs) != 1 || o2.Identifier(accs[0]) != "openai:account:other" {
		t.Fatalf("CODEX_HOME: %+v", accs)
	}
}

func TestOpenAIReadQuotas(t *testing.T) {
	acc := contract.LocalAccount{
		Provider: "openai",
		Label:    "OpenAI (ChatGPT Plus)",
		Type:     "subscription",
		Tools:    []string{"codex"},
		Conf:     map[string]any{"cle": "openai:account:acct1", "plan": "plus"},
	}

	// No session quota source wired.
	o := &OpenAI{}
	if cond := o.ReadQuotasCondition(acc); cond == "" {
		t.Fatal("expected non-empty condition without source")
	}
	var failure *contract.Failure
	if _, err := o.ReadQuotas(acc); !errors.As(err, &failure) {
		t.Fatalf("without source: want *contract.Failure, got %v", err)
	}
	// #518: the refusal carries the distinct structured code, so the UI can render
	// it neutrally instead of as a generic read failure.
	if failure.Code != apiv3.QuotaReadNoRecentRateLimit {
		t.Fatalf("without source: want code %q, got %q", apiv3.QuotaReadNoRecentRateLimit, failure.Code)
	}
	if code := o.ReadQuotasConditionCode(acc); code != apiv3.QuotaReadNoRecentRateLimit {
		t.Fatalf("ReadQuotasConditionCode: want %q, got %q", apiv3.QuotaReadNoRecentRateLimit, code)
	}

	// Source wired, but no recent measurement yet.
	var current *contract.Quotas
	o.SessionQuotas = func() *contract.Quotas { return current }
	if cond := o.ReadQuotasCondition(acc); cond == "" {
		t.Fatal("expected non-empty condition without recent measure")
	}
	if _, err := o.ReadQuotas(acc); !errors.As(err, &failure) {
		t.Fatalf("without recent measure: want *contract.Failure, got %v", err)
	}
	if failure.Code != apiv3.QuotaReadNoRecentRateLimit {
		t.Fatalf("without recent measure: want code %q, got %q", apiv3.QuotaReadNoRecentRateLimit, failure.Code)
	}
	if code := o.ReadQuotasConditionCode(acc); code != apiv3.QuotaReadNoRecentRateLimit {
		t.Fatalf("ReadQuotasConditionCode: want %q, got %q", apiv3.QuotaReadNoRecentRateLimit, code)
	}

	// Recent measurement available: plan falls back to account Conf when absent.
	current = &contract.Quotas{
		Windows: []contract.Window{
			{Window: "5h", Utilization: 30, ResetAt: "2026-11-29T13:00:00Z"},
			{Window: "week", Utilization: 55, ResetAt: "2026-12-04T10:00:00Z"},
		},
	}
	if cond := o.ReadQuotasCondition(acc); cond != "" {
		t.Fatalf("with recent measure: unexpected condition %q", cond)
	}
	got, err := o.ReadQuotas(acc)
	if err != nil {
		t.Fatalf("ReadQuotas: %v", err)
	}
	if got.Plan != "plus" || got.Reliability != contract.Observed || len(got.Windows) != 2 {
		t.Fatalf("quotas: %+v", got)
	}
	if got.Windows[0].Window != "5h" || got.Windows[0].Utilization != 30 || got.Windows[0].ResetAt != "2026-11-29T13:00:00Z" {
		t.Fatalf("window 0: %+v", got.Windows[0])
	}
}
