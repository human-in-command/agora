package zcodevault

// Test of the vault: dummy vectors only — never the real vault in a test
// (expert safeguard: the key does not leak into logs).

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultRoundTrip(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	vector := EncryptVault("ma-cle-api-factice-49c", "secret-de-test")
	if !strings.HasPrefix(vector, "enc:v1:") {
		t.Fatalf("le vecteur factice devrait porter le préfixe enc:v1 : %q", vector)
	}
	plain, err := DecryptVault(vector)
	if err != nil {
		t.Fatalf("déchiffrement du vecteur factice : %v", err)
	}
	if plain != "ma-cle-api-factice-49c" {
		t.Fatalf("texte clair inattendu (longueur %d)", len(plain))
	}
}

func TestVaultPlainValueIntact(t *testing.T) {
	v, err := DecryptVault("pas-chiffre")
	if err != nil || v != "pas-chiffre" {
		t.Fatalf("une valeur non chiffrée doit revenir telle quelle : %q, %v", v, err)
	}
}

func TestVaultWrongSecret(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	vector := EncryptVault("secret-authentique", "un-autre-secret")
	if _, err := DecryptVault(vector); err == nil {
		t.Fatal("un mauvais secret doit échouer, pas rendre un texte")
	}
}

func TestVaultInvalidFormat(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	if _, err := DecryptVault("enc:v1:pastropde.pointilles"); err == nil {
		t.Fatal("un enc:v1 malformé doit être refusé")
	}
}

// nodePlatform: ZCode's fallback (zcode.cjs) uses Node's os.platform() —
// "win32" on Windows, not "windows" (measured in zcode.cjs:
// `zcode-credential-fallback:${os.platform()}:${os.homedir()}:${username}`).
func TestNodePlatform(t *testing.T) {
	for goos, expected := range map[string]string{
		"windows": "win32", "linux": "linux", "darwin": "darwin",
	} {
		if p := nodePlatform(goos); p != expected {
			t.Errorf("plateformeNode(%s) : %q, attendu %q", goos, p, expected)
		}
	}
}

// A vault encrypted by ZCode's fallback on Windows ("win32") must be
// decrypted by ours on that same machine: same derivation chain.
func TestVaultWindowsFallback(t *testing.T) {
	secret := "zcode-credential-fallback:win32:C:\\Users\\clara:clara"
	vector := EncryptVault("cle-du-plan", secret)
	t.Setenv("ZCODE_CREDENTIAL_SECRET", secret)
	plain, err := DecryptVault(vector)
	if err != nil || plain != "cle-du-plan" {
		t.Fatalf("déchiffrement au repli win32 : %q, %v", plain, err)
	}
}

// bareName: Node (os.userInfo) returns the name alone; Go the SAM form
// "DOMAIN\name" (measured on Windows: node "clara", whoami "alien\clara").
func TestBareName(t *testing.T) {
	for _, cases := range []struct{ entry, expected string }{
		{`alien\clara`, "clara"},
		{"clara", "clara"},
		{`DOM\nom\compose`, "compose"},
	} {
		if had := bareName(cases.entry); had != cases.expected {
			t.Errorf("nomSeul(%q) : %q, attendu %q", cases.entry, had, cases.expected)
		}
	}
}

// -- the OAuth entries of 0.17.0
// --------------------------------------------

// fakeOAuthVault: a dummy OAuth vault, as saveZaiLoginCredentials of
// 0.17.0 sets it up (measured in zcode.cjs on a Windows machine):
// oauth:active_provider, oauth:zai:access_token, zcodejwttoken,
// oauth:zai:user_info and the provider's identity — but NO …:api-key entry
// of the plan.
func fakeOAuthVault(t *testing.T, secret string) string {
	t.Helper()
	entries := map[string]string{
		"oauth:active_provider":  EncryptVault("account:zai-individual-coding-plan", secret),
		"oauth:zai:access_token": EncryptVault("jeton-acces-factice", secret),
		"zcodejwttoken":          EncryptVault("jeton-jwt-factice", secret),
		"oauth:zai:user_info":    EncryptVault(`{"id":1,"email":"x@y.z"}`, secret),
		"account-provider:account:zai-individual-coding-plan:identity": EncryptVault("identite-factice", secret),
		"project-key-location:v1:abc":                                  `{"organizationId":"o","projectId":"p","apiKeyId":"k"}`,
	}
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("coffre factice : %v", err)
	}
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("coffre factice : %v", err)
	}
	return path
}

func TestOAuthEntry(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := fakeOAuthVault(t, "secret-de-test")
	if v, err := Entry(path, ZaiAccessTokenEntry); err != nil || v != "jeton-acces-factice" {
		t.Fatalf("access_token : %q, %v", v, err)
	}
	if v, err := Entry(path, JWTEntry); err != nil || v != "jeton-jwt-factice" {
		t.Fatalf("zcodejwttoken : %q, %v", v, err)
	}
	// a clear entry passes as is (unencrypted value of the vault)
	if v, err := Entry(path, "project-key-location:v1:abc"); err != nil || !strings.HasPrefix(v, "{") {
		t.Fatalf("valeur en clair : %q, %v", v, err)
	}
	if _, err := Entry(path, "oauth:zai:refresh_token"); !errors.Is(err, ErrNoEntry) {
		t.Fatalf("entrée absente : attendu ErrEntreeAbsente, %v", err)
	}
	if _, err := Entry(path+"-absent", ZaiAccessTokenEntry); err == nil || errors.Is(err, ErrNoEntry) {
		t.Fatalf("coffre absent : autre erreur qu'ErrEntreeAbsente attendue, %v", err)
	}
}

func TestOAuthIdentity(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := fakeOAuthVault(t, "secret-de-test")
	// the exact form of the vault, the form without prefix and the one with
	// it: same entry
	for _, pid := range []string{"account:zai-individual-coding-plan", "zai-individual-coding-plan"} {
		v, err := OAuthIdentity(path, pid)
		if err != nil || v != "identite-factice" {
			t.Fatalf("identité pour %q : %q, %v", pid, v, err)
		}
	}
	if _, err := OAuthIdentity(path, "account:autre-fournisseur"); !errors.Is(err, ErrNoEntry) {
		t.Fatalf("identité absente : attendu ErrEntreeAbsente, %v", err)
	}
}

// An OAuth vault has no plan key: AccountKey says so with ErrNoPlanKey —
// the normal state of an account in OAuth, to be told apart from a
// decryption failure.
func TestNoAccountKeyOnOAuthVault(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := fakeOAuthVault(t, "secret-de-test")
	if _, err := AccountKey(path); !errors.Is(err, ErrNoPlanKey) {
		t.Fatalf("attendu ErrClePlanAbsente, %v", err)
	}
}

func TestVaultNames(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "secret-de-test")
	path := fakeOAuthVault(t, "secret-de-test")
	names, err := Names(path)
	if err != nil {
		t.Fatalf("noms : %v", err)
	}
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, expected := range []string{ZaiAccessTokenEntry, "account-provider:account:zai-individual-coding-plan:identity"} {
		if !seen[expected] {
			t.Fatalf("%s absent des noms du coffre", expected)
		}
	}
}
