package installation

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/config"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/update"
)

const formerConfig = `{"url": "https://a", "outils": {"claude-code": {"binaire": "/b", "depots": {"depot": "/d"},
 "modeles": [{"id": "m", "libelle": "M", "defaut": true, "fenetre": 5}], "env": {"binaire": "kept"}}},
 "comptes": {"zai": {"libelle": "Z", "identifiants_zcode": "/v", "outils": ["zcode"]}},
 "decouverte": {"racines": ["/r"], "profondeur": 2}, "mesures": {"toutes_les_s": 60}, "livraison": false,
 "cle_publication": "k", "quotas_toutes_les_s": 900}`

const englishConfig = `{"url": "https://a", "tools": {"claude-code": {"binary": "/b", "repositories": {"depot": "/d"}, "models": [{"id": "m", "label": "M", "default": true, "window": 5}], "env": {"binaire": "kept"}}}, "accounts": {"zai": {"label": "Z", "zcode_credentials": "/v", "tools": ["zcode"]}}, "discovery": {"roots": ["/r"], "depth": 2}, "metrics": {"every_s": 60}, "delivery": false, "publication_key": "k", "quotas_every_s": 900}`

func parsed(t *testing.T, raw string) *pyjson.Object {
	v, err := pyjson.Load([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return pyjson.Obj(v)
}

func TestConfigFileForms(t *testing.T) {
	former := pyjson.Dumps(parsed(t, formerConfig), -1)
	if got := pyjson.Dumps(config.Internal(parsed(t, formerConfig)), -1); got != former {
		t.Errorf("former file: %s", got)
	}
	if got := pyjson.Dumps(config.Internal(parsed(t, englishConfig)), -1); got != former {
		t.Errorf("English file: %s", got)
	}
	if got := pyjson.Dumps(config.FileForm(parsed(t, formerConfig)), -1); got != englishConfig {
		t.Errorf("written: %s", got)
	}
	both := config.Internal(parsed(t, `{"outils": {"old": {}}, "tools": {"new": {}}}`))
	if got := pyjson.Dumps(both, -1); got != `{"outils": {"new": {}}}` {
		t.Errorf("both: %s", got)
	}
}

// Reading a former config.json, and pinning a key it already holds, leave the
// file byte for byte: a previous binary finds it as it was.
func TestFormerConfigNotRewritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	key := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	raw := `{"outils":{},"cle_publication":"` + key + `"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	conf, err := readConf(path)
	if err != nil || !conf.Has("outils") {
		t.Fatalf("%v %v", conf, err)
	}
	if _, ok := update.KeysFromConfig(path)[""]; ok {
		t.Error("empty key")
	}
	if pinned, err := update.PinPublicationKey(path, key); pinned || err != nil {
		t.Fatalf("%v %v", pinned, err)
	}
	if b, _ := os.ReadFile(path); string(b) != raw {
		t.Errorf("rewritten: %s", b)
	}
}
