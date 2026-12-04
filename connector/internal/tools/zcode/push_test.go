package zcode

// Test of the built push: fake vectors — a built-in with two providers, a vault with
// ONE key. The real push is played on the test bench.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

const fakeBuiltin = `{"revision": 30, "config": {"providerConfigRules": {"providerRules": [
  {"providerId": "account:zai-individual-coding-plan", "config": {
     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3"]}},
  {"providerId": "account:zai-team-coding-plan", "config": {
     "access": {"type": "zhipu-account"}, "builtinModelIds": []}}
]}}}`

func TestPushBuilt(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, fakeBuiltin)
	vault := filepath.Join(d, "credentials.json")
	write(t, vault, `{"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": "enc:v1:x.y.z"}`)

	p, err := BuildPush(builtin, func() string { return vault })
	if err != nil {
		t.Fatalf("construire : %v", err)
	}
	// Two providers, one entitled.
	if len(p.Providers) != 2 || len(p.States) != 2 {
		t.Fatalf("deux fournisseurs attendus : %v", p.Providers)
	}
	ind := p.States["account:zai-individual-coding-plan"]
	if ind["entitled"] != true || ind["availability"] != "available" || ind["current"] != true {
		t.Fatalf("le fournisseur avec clé : available/entitled/current : %v", ind)
	}
	team := p.States["account:zai-team-coding-plan"]
	if team["entitled"] != false || team["availability"] != "unavailable" || team["current"] != false {
		t.Fatalf("le fournisseur sans clé : unavailable : %v", team)
	}
	// The composite revision: zcode-builtin:<revision>:<sha256 of the path>.
	abs, _ := filepath.Abs(builtin)
	if !strings.HasPrefix(p.Revision, "zcode-builtin:30:") || !strings.Contains(p.Revision, hashed(abs)) {
		t.Fatalf("révision composite inattendue : %s", p.Revision)
	}
	if p.Revision != p.BasedOnZCodeBuiltinRevision {
		t.Fatal("basedOn = révision du fichier chargé")
	}
	// The providers form: {pid: {access: {type, entitled}, builtinModelIds?}} — access
	// FLAT under the identifier (measured: the "config" wrapper is refused).
	acc, _ := p.Providers["account:zai-individual-coding-plan"]["access"].(map[string]any)
	if acc["type"] != "zhipu-account" || acc["entitled"] != true {
		t.Fatalf("forme providers inattendue : %v", p.Providers)
	}
	if p.Providers["account:zai-individual-coding-plan"]["builtinModelIds"] == nil {
		t.Fatal("builtinModelIds rendu quand le built-in les porte")
	}
	// Serializable as is for the call.
	b, err := json.Marshal(map[string]any{
		"revision": p.Revision, "basedOnZCodeBuiltinRevision": p.BasedOnZCodeBuiltinRevision,
		"providers": p.Providers, "states": p.States})
	if err != nil || !strings.Contains(string(b), "zhipu-account") {
		t.Fatalf("sérialisation : %v %s", err, b)
	}
}

// An empty or absent built-in path: an error that SAYS so — never reading the
// current directory (acceptance testing: `filepath.Abs("")` pointed there, and the
// message said "is a directory").
func TestPushBuiltinNotFound(t *testing.T) {
	if _, err := BuildPush("", nil); err == nil ||
		!strings.Contains(err.Error(), "ZCode built-in not found") {
		t.Fatalf("chemin vide : %v", err)
	}
	if _, err := BuildPush(filepath.Join(t.TempDir(), "absent.json"), nil); err == nil ||
		!strings.Contains(err.Error(), "ZCode built-in not found") {
		t.Fatalf("fichier absent : %v", err)
	}
}

func TestPushWithoutVault(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, fakeBuiltin)
	p, err := BuildPush(builtin, func() string { return filepath.Join(d, "absent.json") })
	if err != nil {
		t.Fatalf("sans coffre : %v", err)
	}
	for pid, st := range p.States {
		if st["entitled"] != false {
			t.Fatalf("%s devrait être sans droit : %v", pid, st)
		}
	}
}

func hashed(path string) string {
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%x", sum)[:16]
}

// an OAuth vault (0.17.0 — provider identity + access_token, no more plan key) makes
// the provider entitled/available/current, as the engine does (extract `njn`).
func TestPushOAuthVault(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, fakeBuiltin)
	vault := filepath.Join(d, "credentials.json")
	write(t, vault, `{
	 "oauth:zai:access_token": "enc:v1:x.y.z",
	 "oauth:zai:user_info": "enc:v1:x.y.z",
	 "zcodejwttoken": "enc:v1:x.y.z",
	 "account-provider:account:zai-individual-coding-plan:identity": "enc:v1:x.y.z"}`)

	p, err := BuildPush(builtin, func() string { return vault })
	if err != nil {
		t.Fatalf("construire : %v", err)
	}
	ind := p.States["account:zai-individual-coding-plan"]
	if ind["entitled"] != true || ind["availability"] != "available" || ind["current"] != true {
		t.Fatalf("coffre OAuth : fournisseur attendu available/current : %v", ind)
	}
	// the other provider, without identity: not entitled
	team := p.States["account:zai-team-coding-plan"]
	if team["entitled"] != false {
		t.Fatalf("sans identité, pas entitled : %v", team)
	}
}

// the access_token of the family without provider identity is not enough (the exact
// semantics of the engine: identity AND access_token).
func TestOAuthEntitleRequiresIdentity(t *testing.T) {
	keys := map[string]bool{"oauth:zai:access_token": true}
	if entitleOAuth(keys, "account:zai-individual-coding-plan") {
		t.Fatal("access_token seul : pas entitled")
	}
	keys["account-provider:zai-individual-coding-plan:identity"] = true
	if !entitleOAuth(keys, "account:zai-individual-coding-plan") {
		t.Fatal("identité + access_token : entitled")
	}
	// another family (bigmodel): its access_token, not that of zai
	bigKeys := map[string]bool{"oauth:zai:access_token": true,
		"account-provider:bigmodel-coding-plan:identity": true}
	if entitleOAuth(bigKeys, "account:bigmodel-coding-plan") {
		t.Fatal("bigmodel exige oauth:bigmodel:access_token")
	}
	bigKeys["oauth:bigmodel:access_token"] = true
	if !entitleOAuth(bigKeys, "account:bigmodel-coding-plan") {
		t.Fatal("bigmodel complet : entitled")
	}
}

// (acceptance testing) the pid of the plan comes from the CATALOG — the engine only
// reads account-provider:<pid of the catalog>:identity. Measured form of the 0.17.0
// built-in of a Windows machine (revision 33).
func TestPlanProviderID(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, `{"revision": 33, "config": {"providerConfigRules": {"providerRules": [
	  {"providerId": "account:zai-team-coding-plan", "config": {
	     "access": {"type": "zhipu-account", "mode": "team-coding-plan", "accountType": "zai"}}},
	  {"providerId": "account:zai-individual-coding-plan", "config": {
	     "access": {"type": "zhipu-account", "mode": "individual-coding-plan", "accountType": "zai"},
	     "builtinModelIds": ["GLM-5.3", "GLM-5.3-Flash"]}}
	]}}}`)
	if pid := planProviderID(builtin); pid != "account:zai-individual-coding-plan" {
		t.Fatalf("pid du plan : %q", pid)
	}
	// silent or absent built-in: "" (completion falls back to the measured form)
	if pid := planProviderID(filepath.Join(d, "absent.json")); pid != "" {
		t.Fatalf("built-in absent : %q", pid)
	}
	if pid := planProviderID(""); pid != "" {
		t.Fatalf("chemin vide : %q", pid)
	}
}
