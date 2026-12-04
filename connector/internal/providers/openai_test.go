package providers

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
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
	if a.Provider != "openai" || a.Label != "OpenAI (ChatGPT Free)" || len(a.Tools) != 1 || a.Tools[0] != "codex" {
		t.Fatalf("unexpected account: %+v", a)
	}
	if o.Identifier(a) != "openai:account:acct9" {
		t.Fatalf("identifier: %q", o.Identifier(a))
	}
	if _, ok := any(o).(contract.ReadsQuotas); ok {
		t.Fatal("openai must not declare ReadsQuotas")
	}
	if o.WhyNot()["agora/account.quota.read"] == "" {
		t.Fatal("quota reason missing")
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
