package providers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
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

func TestMistralDoesNotProbeQuotas(t *testing.T) {
	var p contract.Provider = &Mistral{}
	if _, ok := p.(contract.ReadsQuotas); ok {
		t.Fatal("Mistral provider must not probe undocumented quota APIs")
	}
	if reason := (&Mistral{}).WhyNot()["agora/account.quota.read"]; reason == "" {
		t.Fatal("expected WhyNot reason for quota read")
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
