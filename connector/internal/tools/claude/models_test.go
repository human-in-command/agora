package claude

// The model catalog — the machine config takes priority, then the Anthropic
// account (cache: a successful read is good for 1 h, a failure gives 5 min of
// peace, the last success survives), otherwise the static fallback, and the
// default is marked only when the tool's settings say so. No network: the API
// read is injected.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func claudeBench(t *testing.T, conf *pyjson.Object) *Claude {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return New(machine.LocalePath(), conf, nil)
}

// Without an account (API read failing): the declared static fallback — full
// identifiers, each with its measured window (1 M everywhere except the two dated
// 4-5 models at 200 k), no default marked.
func TestCatalogStaticFallback(t *testing.T) {
	c := claudeBench(t, nil)
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		return nil, errors.New("compte muet")
	}
	l := c.CatalogModels()
	if len(l) != len(staticModels) {
		t.Fatalf("le repli statique (%d modèles) : %d rendus", len(staticModels), len(l))
	}
	for i, m := range l {
		if m.ID != staticModels[i].ID || m.Label != "" || m.Default {
			t.Fatalf("entrée %d nue attendue : %+v", i, m)
		}
		if m.Window != staticModels[i].Window {
			t.Fatalf("entrée %d : fenêtre du repli (%d) : %d",
				i, staticModels[i].Window, m.Window)
		}
		switch m.ID {
		case "claude-opus-4-5-20251101", "claude-haiku-4-5-20251001":
			if m.Window != 200000 {
				t.Fatalf("%s : 200000 attendus (mesuré 07/10) : %d", m.ID, m.Window)
			}
		default:
			if m.Window != 1000000 {
				t.Fatalf("%s : 1000000 attendus (mesuré 07/10) : %d", m.ID, m.Window)
			}
		}
	}
}

// The successful read serves for one hour: two requests, a single call.
func TestDynamicCatalogCached(t *testing.T) {
	c := claudeBench(t, nil)
	calls := 0
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		calls++
		return []contract.CatalogModel{{ID: "claude-opus-5-5"}, {ID: "claude-sonnet-5-5"}}, nil
	}
	l := c.CatalogModels()
	if len(l) != 2 || l[0].ID != "claude-opus-5-5" {
		t.Fatalf("le catalogue du compte : %v", l)
	}
	if l = c.CatalogModels(); len(l) != 2 || calls != 1 {
		t.Fatalf("une lecture fraîche ne se redouble pas : %d appel(s)", calls)
	}
	// stale: re-read
	c.modelsTriedAt = time.Now().Add(-2 * time.Hour)
	c.CatalogModels()
	if calls != 2 {
		t.Fatalf("une lecture périmée se refait : %d appel(s)", calls)
	}
}

// A failure does not replace the last success; without any success, the static
// fallback — and the failure is not repeated right away.
func TestCatalogFailureKeepsSuccess(t *testing.T) {
	c := claudeBench(t, nil)
	silentOnes := false
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		if silentOnes {
			return nil, errors.New("api morte")
		}
		return []contract.CatalogModel{{ID: "claude-opus-5-5"}}, nil
	}
	c.CatalogModels()
	silentOnes = true
	c.modelsTriedAt = time.Now().Add(-2 * time.Hour) // stale: we retry
	if l := c.CatalogModels(); len(l) != 1 || l[0].ID != "claude-opus-5-5" {
		t.Fatalf("l'échec garde la dernière réussite : %v", l)
	}
	if l := c.CatalogModels(); len(l) != 1 {
		t.Fatalf("l'échec ne se redouble pas dans la foulée : %v", l)
	}
	c.modelsRead = nil
	if l := c.CatalogModels(); len(l) != len(staticModels) {
		t.Fatalf("sans aucune réussite, le repli statique : %v", l)
	}
}

// The tool's section in the config replaces everything — strings and described
// entries, as the server-side declaration — without touching the account.
func TestCatalogConfigTakesPriority(t *testing.T) {
	conf := pyjson.O("modeles", []any{"claude-opus-5-5",
		pyjson.O("id", "claude-sonnet-5-5", "libelle", "Sonnet 5.5", "defaut", true)})
	c := claudeBench(t, conf)
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		t.Fatal("la config posée, le compte n'est pas lu")
		return nil, nil
	}
	l := c.CatalogModels()
	if len(l) != 2 || l[0].ID != "claude-opus-5-5" || l[0].Default {
		t.Fatalf("entrée nue : %+v", l[0])
	}
	if l[1].Label != "Sonnet 5.5" || !l[1].Default {
		t.Fatalf("entrée décrite : %+v", l[1])
	}
}

// The marked default is that of the tool's SETTINGS (settings.json, "model")
// when it is in the catalog — absent, no entry is marked.
func TestToolSettingsDefault(t *testing.T) {
	c := claudeBench(t, nil)
	c.readAPIModels = func() ([]contract.CatalogModel, error) {
		return []contract.CatalogModel{{ID: "claude-opus-5-5"}, {ID: "claude-sonnet-5-5"}}, nil
	}
	os.MkdirAll(c.root, 0o700)
	os.WriteFile(filepath.Join(c.root, "settings.json"),
		[]byte(`{"model": "claude-sonnet-5-5"}`), 0o600)
	l := c.CatalogModels()
	if l[0].Default || !l[1].Default {
		t.Fatalf("le défaut marqué est celui des réglages : %v", l)
	}
	if l2 := c.CatalogModels(); l2[0].Default || !l2[1].Default {
		t.Fatalf("le cache n'est pas marqué en place : %v", l2)
	}
}

// The service's response (observed shape, windows included): the readable
// identifiers, in order, silent entries set aside; `max_input_tokens` carried by
// each — absent, null or not an integer: 0, the field is not sent. Without
// network.
func TestResponseModels(t *testing.T) {
	l, err := responseModels([]byte(`{"data": [
	  {"id": "claude-opus-5-5", "display_name": "Opus", "max_input_tokens": 1000000},
	  {"type": "model", "id": "claude-haiku-4-5-20251001", "max_input_tokens": 200000},
	  {"id": "claude-fable-5-1", "max_input_tokens": null},
	  {"id": "claude-fable-5", "max_input_tokens": "beaucoup"},
	  {"id": ""},
	  {"id": "  "},
	  {"pas": "d'identifiant"}]}`))
	if err != nil || len(l) != 4 {
		t.Fatalf("réponse : %v %v", l, err)
	}
	if l[0].ID != "claude-opus-5-5" || l[0].Window != 1000000 {
		t.Fatalf("fenêtre portée : %+v", l[0])
	}
	if l[1].ID != "claude-haiku-4-5-20251001" || l[1].Window != 200000 {
		t.Fatalf("fenêtre portée : %+v", l[1])
	}
	if l[2].Window != 0 || l[3].Window != 0 {
		t.Fatalf("sans max_input_tokens lisible, pas de fenêtre : %+v %+v", l[2], l[3])
	}
	if _, err := responseModels([]byte(`{"data": []}`)); err == nil {
		t.Fatal("aucun modèle : une erreur")
	}
	if _, err := responseModels([]byte("pas json")); err == nil {
		t.Fatal("illisible : une erreur")
	}
}

// AnthropicModels stops BEFORE any network when the credentials are missing —
// the only errors that do not depend on the service.
func TestAnthropicModelsWithoutCredentials(t *testing.T) {
	if _, err := AnthropicModels(filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Fatal("identifiants absents : une erreur")
	}
	f := filepath.Join(t.TempDir(), ".credentials.json")
	os.WriteFile(f, []byte(`{"autre": true}`), 0o600)
	if _, err := AnthropicModels(f); err == nil {
		t.Fatal("sans jeton : une erreur")
	}
}
