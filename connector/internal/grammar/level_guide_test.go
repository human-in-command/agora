package grammar

import (
	"os"
	"strings"
	"testing"

	"agora/shared/apiv3"
)

// The levels the server quotes when it asks an agent for one (apiv3.LevelGuide) are the
// text of the help of `agora spawn --level`: one source, checked here.
func TestSpawnLevelHelpCarriesTheLevelGuide(t *testing.T) {
	b, err := os.ReadFile("../../grammaire.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), strings.NewReplacer("'", `'`, `"`, `\"`).Replace(apiv3.LevelGuide)) {
		t.Fatalf("grammaire.json does not carry apiv3.LevelGuide: %q", apiv3.LevelGuide)
	}
}
