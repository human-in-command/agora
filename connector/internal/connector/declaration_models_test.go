package connector

// The model catalogue declared in the installation body (field `modeles` —
// the EXACT form the `extra=forbid` server route accepts), and the model of
// a spawn checked again against this catalogue. No real claude or zcode: the
// configured binary does not exist, zcode's folder is not allowed.

import (
	"agora/connector/internal/v3fake"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
	"agora/connector/internal/tools/zcode"
)

var updateGolden = flag.Bool("maj-golden", false, "réécrire testdata/installations-383.json")

// modelsBench: a connector of both tools, throwaway HOME — Claude Code
// without credentials (catalogue: static fallback), ZCode with a dummy
// built-in, ONE key in the vault and the model set in its CLI's config. The
// dummy built-in carries modelRules, a faithful excerpt of the real file —
// the generic default `.*` -> 200000, the glm-5.3 rule -> 1,000,000, and the
// glm-5.3-flash rule WITHOUT contextWindow (it does not override the
// previous one).
func modelsBench(t *testing.T) *Connector {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	builtin := filepath.Join(d, "zcode-builtin.json")
	writeBuiltin(t, builtin, `{"revision": 30, "config": {"providerConfigRules": {"providerRules": [
	  {"providerId": "account:zai-individual-coding-plan", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3", "GLM-5.3-Flash"]}},
	  {"providerId": "account:bigmodel", "config": {
	     "access": {"type": "zhipu-account"}, "builtinModelIds": ["GLM-5.3"]}}
	]},
	"modelConfigRules": {"modelRules": [
	  {"modelMatch": ".*", "config": {"properties": {"contextWindow": 200000}}},
	  {"modelMatch": ".*\\[1m\\]", "config": {"properties": {"contextWindow": 1000000}}},
	  {"modelMatch": ".*glm-5(?:[.\\-:/\\[].*)?", "config": {"properties": {"contextWindow": 200000}}},
	  {"modelMatch": ".*glm-5\\.3(?:-flash)?(?:[.\\-:/\\[].*)?", "config": {"properties": {"contextWindow": 1000000}}},
	  {"modelMatch": ".*glm-5\\.3-flash(?:[.\\-:/\\[].*)?", "config": {}}
	]}}}`)
	t.Setenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE", builtin)
	writeBuiltin(t, filepath.Join(d, ".zcode", "v2", "credentials.json"),
		`{"account-provider:coding-plan:account:zai-individual-coding-plan:account:405a:api-key": "enc:v1:x.y.z"}`)
	writeBuiltin(t, filepath.Join(d, ".zcode", "cli", "config.json"),
		`{"model": "account:zai-individual-coding-plan/GLM-5.3"}`)
	m := machine.LocalePath()
	c := &Connector{Conf: pyjson.New(), Machine: m,
		Tools:   []contract.Tool{claude.New(m, nil, nil), zcode.New(m, nil, nil)},
		Journal: func(string) {},
		states:  map[string]string{claude.Tool: "confirme", zcode.Tool: "confirme"},
		installations: map[string]*contract.Installation{
			claude.Tool: {Binary: "/nulle/part/claude", Version: "2.1.280"},
			zcode.Tool:  {Binary: "/nulle/part/zcode", Version: "0.16.9"}},
		repos: map[string]repos{},
		rules: &contract.Rules{Roots: []string{filepath.Join(d, "racine")}}}
	return c
}

func writeBuiltin(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bodyInstallations: the installation entries of the declaration body,
// the list as it goes to the server.
func bodyInstallations(t *testing.T, c *Connector) []any {
	t.Helper()
	// translated back to the old dialect, which the golden file (also read by
	// the server's tests) is written in; fails on anything the contract does
	// not understand.
	e, err := v3fake.Back("PUT", "/api/v3/connector/installations", c.DeclarationBody())
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.List(pyjson.Obj(e.Body).Get("installations"))
}

func modelIDs(l []any) []string {
	var out []string
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
			continue
		}
		o := pyjson.Obj(x)
		out = append(out, pyjson.Str(o.Get("id")))
	}
	return out
}

func TestDeclarationCarriesCatalogs(t *testing.T) {
	c := modelsBench(t)
	var claudeEntry, zcodeEntry *pyjson.Object
	for _, x := range bodyInstallations(t, c) {
		o := pyjson.Obj(x)
		switch pyjson.Str(o.Get("outil")) {
		case "claude-code":
			claudeEntry = o
		case "zcode":
			zcodeEntry = o
		}
	}
	if claudeEntry == nil || zcodeEntry == nil {
		t.Fatalf("les deux outils doivent être déclarés")
	}
	// Claude Code: the static fallback (no credentials in the throwaway
	// HOME), each entry carrying its measured window, no default marked —
	// never guessed.
	l := pyjson.List(claudeEntry.Get("modeles"))
	if len(l) < 3 {
		t.Fatalf("le repli statique de Claude Code doit être déclaré : %v", l)
	}
	for i, x := range l {
		o := pyjson.Obj(x)
		if o == nil {
			t.Fatalf("avec sa fenêtre, l'entrée %d est un objet décrit : %v", i, x)
		}
		if n, _ := pyjson.Int(o.Get("fenetre")); n < 1 {
			t.Fatalf("l'entrée %d porte sa fenêtre (mesurée le 07/10) : %v", i, x)
		}
		if pyjson.Truthy(o.Get("defaut")) {
			t.Fatalf("le repli statique ne marque aucun défaut : %v", x)
		}
	}
	// ZCode: the builtinModelIds of the entitled provider ONLY, default =
	// the model set in the CLI's config, windows of the built-in's
	// modelRules — GLM-5.3-Flash keeps the million of its rule: the
	// glm-5.3-flash rule (without contextWindow) overrides nothing.
	zl := pyjson.List(zcodeEntry.Get("modeles"))
	if ids := modelIDs(zl); !reflect.DeepEqual(ids,
		[]string{"account:zai-individual-coding-plan/GLM-5.3",
			"account:zai-individual-coding-plan/GLM-5.3-Flash"}) {
		t.Fatalf("catalogue ZCode : %v", ids)
	}
	if len(zl) != 2 {
		t.Fatalf("deux entrées attendues : %v", zl)
	}
	firstOne := pyjson.Obj(zl[0])
	if firstOne == nil || !pyjson.Truthy(firstOne.Get("defaut")) {
		t.Fatalf("GLM-5.3 (modèle de la CLI) porte le défaut : %v", zl[0])
	}
	for i, want := range []int{1000000, 1000000} {
		if n, _ := pyjson.Int(pyjson.Obj(zl[i]).Get("fenetre")); int(n) != want {
			t.Fatalf("fenêtre de l'entrée %d : %d attendue, %v", i, want, zl[i])
		}
	}
}

// The exact form the extra=forbid server route accepts: a described entry
// carries ONLY {id, libelle?, defaut?} — the pattern of the `modes`
// incident. Also replayed on the Python side (test_catalogue_modeles).
func TestInstallationBodyExact(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("golden : les capacités déclarées varient par système")
	}
	if *updateGolden {
		writeGolden(t, modelsBench(t))
		return
	}
	c := modelsBench(t)
	body := pyjson.O("installations", bodyInstallations(t, c))
	got := pyjson.Dumps(body, 1) + "\n"
	path := filepath.Join("testdata", "installations-383.json")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden absent (régénérer : go test ./internal/connecteur -run TestCorpsInstallationExact -maj-golden) : %v", err)
	}
	if got != string(want) {
		t.Fatalf("le corps d'installation a changé — régénérer et relire le golden\n--- golden ---\n%s\n--- obtenu ---\n%s",
			want, got)
	}
	// the form of the model entries, checked key by key (`fenetre` is the
	// fourth allowed field)
	var reread struct {
		Installations []struct {
			Tool   string            `json:"outil"`
			Models []json.RawMessage `json:"modeles"`
		} `json:"installations"`
	}
	if err := json.Unmarshal(want, &reread); err != nil {
		t.Fatal(err)
	}
	for _, i := range reread.Installations {
		for _, m := range i.Models {
			var inputValue map[string]any
			if err := json.Unmarshal(m, &inputValue); err == nil {
				for k := range inputValue {
					if k != "id" && k != "libelle" && k != "defaut" && k != "fenetre" {
						t.Fatalf("%s : champ intrus %q dans une entrée de modèle", i.Tool, k)
					}
				}
			}
		}
	}
}

func writeGolden(t *testing.T, c *Connector) {
	t.Helper()
	if err := os.MkdirAll("testdata", 0o755); err != nil {
		t.Fatal(err)
	}
	body := pyjson.O("installations", bodyInstallations(t, c))
	if err := os.WriteFile(filepath.Join("testdata", "installations-383.json"),
		[]byte(pyjson.Dumps(body, 1)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
