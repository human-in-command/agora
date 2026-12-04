package zcode

// the measurement contract at adapter level — zcode reads a FILL level (the last
// `main_turn` request of the local database), and a database that cannot be read
// returns a failed Context with its reason: no more silence (a machine once showed
// nothing at all).

import (
	"path/filepath"
	"testing"

	"agora/connector/internal/contract"
)

func TestReadContextReturnsFill(t *testing.T) {
	z := &ZCode{base: readableBase(t), metrics: map[string]datedMetric{}}
	cx, err := z.ReadContext(&contract.LocalSession{Tool: Tool, Key: "s"})
	if err != nil || cx == nil {
		t.Fatalf("mesure attendue : err %v, %+v", err, cx)
	}
	if cx.Nature != contract.NatureFill {
		t.Errorf("nature : %q, veut remplissage", cx.Nature)
	}
	if cx.State != "" {
		t.Errorf("état inattendu : %q", cx.State)
	}
}

func TestReadContextReportsFailure(t *testing.T) {
	z := &ZCode{base: filepath.Join(t.TempDir(), "absente.sqlite"),
		metrics: map[string]datedMetric{}}
	cx, err := z.ReadContext(&contract.LocalSession{Tool: Tool, Key: "s"})
	if err != nil {
		t.Fatalf("l'échec se porte dans le Contexte, pas dans err : %v", err)
	}
	if cx == nil || cx.State != contract.FailureState || cx.Reason == "" {
		t.Fatalf("Contexte d'échec attendu, raison à l'appui : %+v", cx)
	}
	if cx.Nature != contract.NatureFill {
		t.Errorf("nature : %q, veut remplissage", cx.Nature)
	}
}
