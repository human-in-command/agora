package zcode

// Test of the project token exchange: a FAKE Z.ai server that follows the protocol
// measured in zcode.cjs 0.17.0 — login, getCustomerInfo (loginToken WITHOUT
// Bearer), api_keys, access_tokens. No real secret, no outgoing network call.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/zcodevault"
)

func TestAccountScope(t *testing.T) {
	// the exact writing of JSON.stringify([pid, type, identity, access_token]),
	// hashed: the hash of the literal string must equal our computation.
	expected := tokenFingerprint(`["account:zai-individual-coding-plan","zai","une-identite","un-acces"]`)
	if had := accountScope("account:zai-individual-coding-plan", "zai", "une-identite", "un-acces"); had != expected {
		t.Fatalf("accountScope : %q, attendu %q", had, expected)
	}
	// 64 hex, the form of the engine schema
	if len(expected) != 64 {
		t.Fatalf("accountScope : %d caractères, 64 attendus", len(expected))
	}
}

func TestVaultAccountAuthenticationPlanKey(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := filepath.Join(t.TempDir(), "credentials.json")
	b, _ := json.Marshal(map[string]string{
		"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": zcodevault.EncryptVault("cle-plan-factice", "secret-de-test")})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	auth, err := vaultAccountAuthentication(path, "https://injoignable.test", map[string]any{})
	if err != nil || auth["apiKey"] != "cle-plan-factice" || len(auth) != 1 {
		t.Fatalf("clé de plan : %v %v", auth, err)
	}
}

func TestVaultAccountAuthenticationEmpty(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := vaultAccountAuthentication(path, "https://injoignable.test", map[string]any{
		"providerId": "account:zai-individual-coding-plan"})
	if !errors.Is(err, zcodevault.ErrNoPlanKey) || !errors.Is(err, zcodevault.ErrNoEntry) {
		t.Fatalf("coffre vide : les deux absences doivent se voir, %v", err)
	}
	if !strings.Contains(err.Error(), "no Z.ai plan key or OAuth entry") {
		t.Fatalf("message distinct attendu, %v", err)
	}
}
