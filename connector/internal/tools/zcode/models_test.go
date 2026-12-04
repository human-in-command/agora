package zcode

// the catalog — the builtinModelIds of the ENTITLED providers of the built-in (key
// in the vault), "providerId/modelId", the default of the CLI config marked, the
// tool's config section taking priority.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// The catalog only keeps the entitled providers, sorted, each with its models in
// file order.
func TestBuiltinModels(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, `{"revision": 30, "config": {"providerConfigRules": {"providerRules": [
	  {"providerId": "account:zai-team-coding-plan", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3"]}},
	  {"providerId": "account:zai-individual-coding-plan", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3", "GLM-5.3-Flash"]}},
	  {"providerId": "account:bigmodel", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3"]}}
	]}}}`)
	vault := filepath.Join(d, "credentials.json")
	write(t, vault, `{"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": "enc:v1:x.y.z"}`)

	cat := builtinCatalog(builtin, func() string { return vault })
	var ids []string
	for _, m := range cat {
		ids = append(ids, m.ID)
	}
	// team and bigmodel, without key: absent; individual first (sort of the pids)
	if !reflect.DeepEqual(ids, []string{
		"account:zai-individual-coding-plan/GLM-5.3",
		"account:zai-individual-coding-plan/GLM-5.3-Flash"}) {
		t.Fatalf("seuls les fournisseurs entitled : %v", ids)
	}
	// without a vault: nobody is entitled
	if cat := builtinCatalog(builtin, func() string { return filepath.Join(d, "absent.json") }); len(cat) != 0 {
		t.Fatalf("sans coffre : vide, %v", cat)
	}
	// built-in absent or empty path: empty (the declaration lives without it)
	if cat := builtinCatalog("", nil); len(cat) != 0 {
		t.Fatalf("chemin vide : vide, %v", cat)
	}
	if cat := builtinCatalog(filepath.Join(d, "absent.json"), nil); len(cat) != 0 {
		t.Fatalf("built-in absent : vide, %v", cat)
	}
}

// the window of a modelId according to the built-in's modelRules. The rules are
// merged in file order: the generic default `.*` -> 200000, overwritten by the
// specific rule glm-5.3 -> 1,000,000 (the real modelId is "GLM-5.3" in capitals,
// the regex in lowercase: evaluated case-insensitively); the glm-5.3-flash rule
// WITHOUT contextWindow does not overwrite; an unreadable regex is skipped.
func TestRulesWindow(t *testing.T) {
	var rules []modelRule
	if err := json.Unmarshal([]byte(`[
	  {"modelMatch": ".*", "config": {"properties": {"contextWindow": 200000}}},
	  {"modelMatch": ".*glm-5(?:[.\\-:/\\[].*)?", "config": {"properties": {"contextWindow": 200000}}},
	  {"modelMatch": ".*glm-5\\.3(?:-flash)?(?:[.\\-:/\\[].*)?", "config": {"properties": {"contextWindow": 1000000}}},
	  {"modelMatch": ".*glm-5\\.3-flash(?:[.\\-:/\\[].*)?", "config": {}},
	  {"modelMatch": "(", "config": {"properties": {"contextWindow": 131072}}}
	]`), &rules); err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string]int{
		"GLM-5.3":       1000000, // the specific rule overwrites the default, case ignored
		"GLM-5.3-Flash": 1000000, // the rule without contextWindow does not overwrite
		"glm-5.2":       200000,  // the default of the glm-5 rule
		"gpt-9":         200000,  // the generic default (`.*`)
		"GLM-5.3[1m]":   1000000, // the suffix unlocks nothing more here
	} {
		if f := rulesWindow(rules, model); f != want {
			t.Fatalf("%s : %d attendus : %d", model, want, f)
		}
	}
	// Negative proof: without rules, no window (the field is not sent — Agora keeps the
	// hardcoded catalog as a backup).
	if f := rulesWindow(nil, "GLM-5.3"); f != 0 {
		t.Fatalf("sans règles : 0 : %d", f)
	}

	// revision 48 of the real built-in — `(?:.*/)?glm-5(?:-[0-9]{6,8})?` must only
	// match `glm-5` (or `glm-5-YYYYMMDD`) as a full match, never `GLM-5.4`, which
	// inherits from `(?:.*/)?glm[^/]*` (1,000,000).
	var rulesRev48 []modelRule
	if err := json.Unmarshal([]byte(`[
	  {"modelMatch": ".*", "config": {"properties": {"contextWindow": 1000000}}},
	  {"modelMatch": "(?:.*/)?glm[^/]*", "config": {"properties": {"contextWindow": 1000000}}},
	  {"modelMatch": "(?:.*/)?glm-5(?:-[0-9]{6,8})?", "config": {"properties": {"contextWindow": 200000}}}
	]`), &rulesRev48); err != nil {
		t.Fatal(err)
	}
	if f := rulesWindow(rulesRev48, "GLM-5.4"); f != 1000000 {
		t.Fatalf("GLM-5.4 rev 48 : 1000000 attendus, eu %d", f)
	}
	if f := rulesWindow(rulesRev48, "GLM-5"); f != 200000 {
		t.Fatalf("GLM-5 rev 48 : 200000 attendus, eu %d", f)
	}
}

// The catalog carries the built-in windows; a built-in without modelRules carries
// none (the field stays absent).
func TestCatalogWindows(t *testing.T) {
	d := t.TempDir()
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, `{"revision": 30, "config": {"providerConfigRules": {"providerRules": [
	  {"providerId": "account:zai-individual-coding-plan", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3", "GLM-5.3-Flash"]}}
	]}}}`)
	vault := func() string { return filepath.Join(d, "credentials.json") }
	write(t, vault(), `{"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": "enc:v1:x.y.z"}`)
	l := builtinCatalog(builtin, vault)
	if len(l) != 2 || l[0].Window != 0 || l[1].Window != 0 {
		t.Fatalf("sans modelRules : aucune fenêtre : %+v", l)
	}
	write(t, builtin, `{"revision": 30, "config": {"providerConfigRules": {"providerRules": [
	  {"providerId": "account:zai-individual-coding-plan", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3"]}}
	]}, "modelConfigRules": {"modelRules": [
	  {"modelMatch": ".*", "config": {"properties": {"contextWindow": 200000}}},
	  {"modelMatch": ".*glm-5\\.3(?:[.\\-:/\\[].*)?", "config": {"properties": {"contextWindow": 1000000}}}
	]}}}`)
	l = builtinCatalog(builtin, vault)
	if len(l) != 1 || l[0].ID != "account:zai-individual-coding-plan/GLM-5.3" || l[0].Window != 1000000 {
		t.Fatalf("fenêtre des modelRules portée : %+v", l)
	}
}

// The server's bound holds: 32 entries at most, even with several providers.
func TestBuiltinModelsBounded(t *testing.T) {
	d := t.TempDir()
	var rules []string
	for _, m := range []string{"A", "B"} {
		ids := make([]string, contract.MaxModels/2+10)
		for i := range ids {
			ids[i] = fmt.Sprintf(`"GLM-%s-%02d"`, m, i)
		}
		rules = append(rules, fmt.Sprintf(
			`{"providerId": "account:p-%s", "config": {"access": {"type": "x"}, "builtinModelIds": [%s]}}`,
			m, strings.Join(ids, ",")))
	}
	builtin := filepath.Join(d, "zcode-builtin.json")
	write(t, builtin, `{"revision": 1, "config": {"providerConfigRules": {"providerRules": [`+
		strings.Join(rules, ",")+`]}}}`)
	write(t, filepath.Join(d, "credentials.json"),
		`{"account-provider:coding-plan:account:p-A:account:x:api-key": "e", "account-provider:coding-plan:account:p-B:account:x:api-key": "e"}`)
	cat := builtinCatalog(builtin, func() string { return filepath.Join(d, "credentials.json") })
	if len(cat) != contract.MaxModels {
		t.Fatalf("borné à %d : %d", contract.MaxModels, len(cat))
	}
	if cat[0].ID != "account:p-A/GLM-A-00" {
		t.Fatalf("fournisseurs triés, ordre du fichier : %v", cat[:2])
	}
}

// CatalogModels: the default is the model of the CLI config when it is in the
// catalog; the tool's section in the config replaces everything.
func TestModelsCatalogDefaultAndConf(t *testing.T) {
	outsideDevMachine(t) // throwaway HOME + fake built-in
	home, _ := os.UserHomeDir()
	write(t, filepath.Join(home, ".zcode", "v2", "credentials.json"),
		`{"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": "enc:v1:x.y.z"}`)
	write(t, filepath.Join(home, ".zcode", "cli", "config.json"),
		`{"model": "account:zai-individual-coding-plan/GLM-5.3"}`)
	z := &ZCode{conf: pyjson.New()}
	l := z.CatalogModels()
	// the fake built-in (push_test.go) only carries GLM-5.3 on individual
	if len(l) != 1 || l[0].ID != "account:zai-individual-coding-plan/GLM-5.3" || !l[0].Default {
		t.Fatalf("défaut de la CLI marqué : %v", l)
	}
	// the tool config replaces everything
	z.conf = pyjson.O("modeles", []any{"account:zai-team-coding-plan/GLM-5.3"})
	l = z.CatalogModels()
	if len(l) != 1 || l[0].ID != "account:zai-team-coding-plan/GLM-5.3" || l[0].Default {
		t.Fatalf("la config posée remplace le built-in : %v", l)
	}
}

// in headless CLI mode (`0.0.0-dev`), an old desktop directory (`3.14.4`, revision
// 30) must not hide a higher revision (48).
func TestDefaultBuiltinHighestRevision(t *testing.T) {
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("USERPROFILE", d)
	p314 := filepath.Join(d, ".zcode/v2/runtime/provider/linux-x86_64/3.14.4/endpoint-a/zcode-builtin.json")
	pDev := filepath.Join(d, ".zcode/v2/runtime/provider/linux-x86_64/0.0.0-dev/endpoint-a/zcode-builtin.json")
	write(t, p314, `{"revision": 30}`)
	write(t, pDev, `{"revision": 48}`)
	if got := defaultBuiltin(); got != pDev {
		t.Fatalf("plus haute révision attendue (%s), eu %s", pDev, got)
	}
}
