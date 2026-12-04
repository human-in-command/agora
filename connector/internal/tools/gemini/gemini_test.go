package gemini

import (
	"fmt"
	"testing"

	"agora/connector/internal/contract"
)

// Output of `agy models` from agy 1.5.14, measured on a Linux server.
const modelsOutput = "Fetching available models...\n" +
	"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
	"gemini-4-neon-medium\tGemini 4 Neon (Medium)\n" +
	"gemini-4-argon-high\tGemini 4 Argon (High)\n" +
	"gemini-pro-orchestrator-argon\tOrchestrator (Argon)\n" +
	"gemini-pro-orchestrator\tOrchestrator (Carbon)\n" +
	"claude-opus-5-5-medium\tClaude Opus 5.5 (Medium)\n" +
	"gpt-oss-120b-medium\tGPT-OSS 120B (Medium)\n" +
	"modele-futur-inconnu\tModèle Futur\n"

func TestModels(t *testing.T) {
	l := outputModels(modelsOutput)
	if len(l) != 6 || l[1].ID != DefaultModel || !l[1].Default || l[0].Default || l[2].Label != "Orchestrator (Carbon)" {
		t.Fatalf("catalogue (argon doit être écarté, neon-medium en défaut) : %+v", l)
	}
	for _, m := range l {
		if m.ID == "gemini-4-argon-high" || m.ID == "gemini-pro-orchestrator-argon" {
			t.Fatalf("modèle Argon non retiré : %+v", m)
		}
	}
	want := []int{1_048_576, 1_048_576, 1_048_576, 1_000_000, 131_072, 0}
	for i, w := range want {
		if l[i].Window != w {
			t.Fatalf("fenêtre %s : reçu %d, attendu %d", l[i].ID, l[i].Window, w)
		}
	}
	if r := fallbackModels(); len(r) != 1 || r[0].Window != 1_048_576 {
		t.Fatalf("repli : %+v", r)
	}
	if ModelEffort("gemini-4-argon-high") != "high" || ModelEffort("gemini-pro-orchestrator") != "" {
		t.Fatal("effort")
	}
}

// a refusal of the guard rail (never gemini outside a git repository…) is
// definitive — said once, not replayed on each attempt.
func TestDefinitiveRefusal(t *testing.T) {
	r := contract.NewRefusal("jamais gemini hors d'un projet git : %s n'est dans aucun projet", "/x")
	if !finalRefusal(r) {
		t.Fatal("un refus du garde-fou doit être définitif")
	}
	if finalRefusal(fmt.Errorf("agy introuvable")) {
		t.Fatal("une erreur ordinaire reste transitoire")
	}
	if finalRefusal(nil) {
		t.Fatal("pas d'erreur, pas de refus")
	}
}
