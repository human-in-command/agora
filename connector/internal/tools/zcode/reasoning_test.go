package zcode

// the model of a spawn goes with its reasoning level — without it, the engine
// refuses the creation ("Reasoning level is required for account:…/GLM-5.3",
// observed). The level: the requested one if allowed for this model, otherwise
// ZCode's default (the one the engine announces, otherwise the last of the list,
// like its interface). Pure functions, on the settings returned by session/create.

import (
	"reflect"
	"testing"
)

func levels(vs ...string) []any {
	out := []any{}
	for _, v := range vs {
		out = append(out, map[string]any{"value": v, "label": v})
	}
	return out
}

func fakeSettings() map[string]any {
	return map[string]any{
		"model": map[string]any{
			"current": map[string]any{"providerId": "account:zai-individual-coding-plan", "modelId": "GLM-5.3",
				"options": map[string]any{"reasoningLevel": "max"}},
			"available": []any{
				map[string]any{"ref": map[string]any{"providerId": "account:zai-individual-coding-plan",
					"modelId": "GLM-5.3"}, "label": "GLM-5.3",
					"reasoning": map[string]any{"levels": levels("low", "high", "max"), "defaultLevel": "max"}},
				map[string]any{"ref": map[string]any{"providerId": "account:zai-individual-coding-plan",
					"modelId": "GLM-5.3-Flash"}, "label": "GLM-5.3-Flash",
					"reasoning": map[string]any{"levels": levels("disabled", "enabled")}},
				map[string]any{"ref": map[string]any{"providerId": "account:zai-start-plan",
					"modelId": "GLM-5.3-Flash"}, "label": "GLM-5.3-Flash",
					"reasoning": map[string]any{"levels": levels("low", "high")}},
				map[string]any{"ref": map[string]any{"providerId": "local", "modelId": "sans-raisonnement"},
					"label": "x"},
			},
		},
		"thoughtLevel": map[string]any{"enabled": true, "current": "max", "defaultLevel": "max",
			"available": levels("low", "high", "max")},
	}
}

func TestSelectionAllowedRequestedLevel(t *testing.T) {
	s, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3", "high")
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{"providerId": "account:zai-individual-coding-plan", "modelId": "GLM-5.3",
		"options": map[string]any{"reasoningLevel": "high"}}
	if !reflect.DeepEqual(s, expected) {
		t.Fatalf("le niveau demandé, permis, part avec le modèle : %v", s)
	}
}

// The observed refusal: a model without a level. Without a requested level, the
// default announced by the engine for THIS model.
func TestSelectionWithoutLevelEngineDefault(t *testing.T) {
	s, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3", "")
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != "max" {
		t.Fatalf("sans niveau demandé, le défaut du modèle (max) : %v", s)
	}
}

// Without an announced default: the last level of the list (ZCode's interface does
// the same). A requested level outside the list (that of another model) does not go
// out: the default replaces it.
func TestSelectionDefaultLastLevelAndUnlistedLevel(t *testing.T) {
	for _, requested := range []string{"", "max"} {
		s, err := modelSelection(fakeSettings(), "account:zai-individual-coding-plan/GLM-5.3-Flash", requested)
		if err != nil {
			t.Fatal(err)
		}
		if o, _ := s["options"].(map[string]any); o == nil || o["reasoningLevel"] != "enabled" {
			t.Fatalf("demande %q : le dernier niveau du modèle (enabled) : %v", requested, s)
		}
	}
}

// A model without a reasoning level goes without options.
func TestSelectionModelWithoutReasoning(t *testing.T) {
	s, err := modelSelection(fakeSettings(), "local/sans-raisonnement", "max")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, map[string]any{"providerId": "local", "modelId": "sans-raisonnement"}) {
		t.Fatalf("pas d'options pour un modèle sans niveaux : %v", s)
	}
}

// An identifier without a provider: only one engine model may bear that name; two
// (two plans): refusal, never a random choice.
func TestSelectionWithoutProvider(t *testing.T) {
	s, err := modelSelection(fakeSettings(), "GLM-5.3", "")
	if err != nil || s["providerId"] != "account:zai-individual-coding-plan" {
		t.Fatalf("un seul GLM-5.3 : il est retenu : %v %v", s, err)
	}
	if _, err := modelSelection(fakeSettings(), "GLM-5.3-Flash", ""); err == nil {
		t.Fatal("deux GLM-5.3-Flash (deux forfaits) : ambigu, refusé")
	}
}

func TestSelectionModelUnknownToEngine(t *testing.T) {
	if _, err := modelSelection(fakeSettings(), "zai/GLM-9", ""); err == nil {
		t.Fatal("un modèle absent des réglages du moteur est refusé (l'échec se voit)")
	}
	if _, err := modelSelection(map[string]any{}, "zai/GLM-5.3", ""); err == nil {
		t.Fatal("des réglages sans liste de modèles : refus")
	}
}

// Without a requested model, a level alone: set if allowed and different from the
// current level; otherwise nothing.
func TestLevelOnly(t *testing.T) {
	r := fakeSettings()
	if n := levelOnly(r, "high"); n != "high" {
		t.Fatalf("niveau permis, différent du courant : posé (%q)", n)
	}
	for _, d := range []string{"", "max", "xhigh"} {
		if n := levelOnly(r, d); n != "" {
			t.Fatalf("demande %q : rien à poser (%q)", d, n)
		}
	}
}
