package cursor

// cursor-agent's models — the catalog read from `cursor-agent models` (cached),
// the model of a spawn kept on each resume, and the turn's model re-read from the
// result. No spawn mode any more, never `--mode`.

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// modelsOutput: a faithful excerpt of `cursor-agent models` (2026.10.01,
// measured on the Linux server) — the header, the blank line, the double spaces
// and the zero-width spaces (U+200B) at the end of some labels.
const modelsOutput = "Available models\n\n" +
	"auto - Auto (default)\n" +
	"gpt-5.3-codex-low - Codex 5.3 Low\n" +
	"gpt-5.3-codex - Codex 5.3\n" +
	"composer-2.5 - Composer 2.5\n" +
	"claude-opus-5-thinking-high - Claude Opus 5 1M Thinking\n" +
	"claude-fable-5-thinking-xhigh - Claude Fable 5 1M Extra High Thinking (NO ZDR)\n" +
	"grok-4.7-low-fast - Grok 4.7  Low Fast\u200b\u200b\n" +
	"\x1b[2mTip: use --model <id>\x1b[0m\n"

func TestOutputModels(t *testing.T) {
	l := outputModels(modelsOutput)
	want := []contract.CatalogModel{
		{ID: "auto", Label: "Auto", Default: true},
		{ID: "gpt-5.3-codex-low", Label: "Codex 5.3 Low"},
		{ID: "gpt-5.3-codex", Label: "Codex 5.3"},
		{ID: "composer-2.5", Label: "Composer 2.5"},
		{ID: "claude-opus-5-thinking-high", Label: "Claude Opus 5 1M Thinking", Window: 1_000_000},
		{ID: "claude-fable-5-thinking-xhigh", Label: "Claude Fable 5 1M Extra High Thinking (NO ZDR)", Window: 1_000_000},
		{ID: "grok-4.7-low-fast", Label: "Grok 4.7 Low Fast"},
	}
	if !reflect.DeepEqual(l, want) {
		t.Fatalf("catalogue\n%+v\nattendu\n%+v", l, want)
	}
}

// the window is read from the CLI label; no false positive on versions ("5.3",
// "4.7") nor on a glued word.
func TestLabelWindow(t *testing.T) {
	for label, want := range map[string]int{
		"Claude Opus 5.5 1M High":     1_000_000,
		"Claude Sonnet 5.5 300K High": 300_000,
		"Modèle 1.5M":                 1_500_000,
		"Codex 5.3 Low":               0,
		"Composer 2.5":                0,
		"Auto":                        0,
		"":                            0,
		"Grok 4.7 Low Fast":           0,
		"Truc 12Mo":                   0,
		"Truc 1m":                     0,
	} {
		if got := LabelWindow(label); got != want {
			t.Errorf("%q : %d, attendu %d", label, got, want)
		}
	}
}

func TestOutputModelsBounds(t *testing.T) {
	var b strings.Builder
	b.WriteString("gpt-5.2 - GPT-5.2\nauto - Auto\ngpt-5.2 - doublon\n-x - option\nbad id - espace\n")
	b.WriteString("long - " + strings.Repeat("L", 80) + "\n")
	for i := 0; i < contract.MaxModels+10; i++ {
		b.WriteString("m-" + strconv.Itoa(i) + " - M\n")
	}
	l := outputModels(b.String())
	if len(l) != contract.MaxModels {
		t.Fatalf("borné à %d : %d", contract.MaxModels, len(l))
	}
	if l[0].ID != "gpt-5.2" || l[1].ID != "auto" || !l[1].Default || l[0].Default {
		t.Fatalf("sans marque « (default) », auto est le défaut : %+v", l[:2])
	}
	if l[2].ID != "long" || len([]rune(l[2].Label)) != contract.MaxModelLabel {
		t.Fatalf("libellé borné à %d : %+v", contract.MaxModelLabel, l[2])
	}
	for _, m := range l {
		if strings.HasPrefix(m.ID, "-") || strings.Contains(m.ID, " ") {
			t.Fatalf("identifiant illisible gardé : %q", m.ID)
		}
	}
	if len(outputModels("Available models\n\nNo models available\n")) != 0 {
		t.Fatal("rien de lisible : vide")
	}
}

func TestTurnArgsModelWithoutMode(t *testing.T) {
	argv, _, err := AgentCommand("linux", "/bin/cursor-agent", Turn{Invite: "x", Folder: "/d", Resumption: agentKey,
		Model: "gpt-5.3-codex", Trust: true})
	if err != nil {
		t.Fatal(err)
	}
	if !containsTail(argv, "--model", "gpt-5.3-codex") || !containsTail(argv, "--resume", agentKey) {
		t.Fatalf("%q", argv)
	}
	argv, _, _ = AgentCommand("linux", "/bin/cursor-agent", Turn{Invite: "x", Folder: "/d"})
	for _, a := range argv {
		if a == "--model" || a == "--mode" {
			t.Fatalf("sans choix, ni --model ni --mode : %q", argv)
		}
	}
	for _, tr := range []Turn{{Model: "-f"}, {Model: "a b"}} {
		tr.Invite, tr.Folder = "x", "/d"
		if _, _, err := AgentCommand("linux", "/bin/cursor-agent", tr); err == nil {
			t.Fatalf("%+v accepté", tr)
		}
	}
	// `--mode` does not go out, even from the machine configuration.
	for _, args := range [][]string{{"--mode", "ask", "--x"}, {"--mode=plan", "--x"}} {
		argv, _, err := AgentCommand("linux", "/bin/cursor-agent", Turn{Invite: "x", Folder: "/d", Args: args})
		if err != nil {
			t.Fatal(err)
		}
		if noMode(argv) != "" || argv[len(argv)-1] != "--x" || slices.Contains(argv, "ask") {
			t.Fatalf("%q : %q", args, argv)
		}
	}
}

// noMode: the first argument that sets a mode ("": none).
func noMode(argv []string) string {
	for _, a := range argv {
		if name, _, _ := strings.Cut(a, "="); name == "--mode" {
			return a
		}
	}
	return ""
}

func TestOutputModelsDropsFastVariantsOnlyWhenTheListWouldBeCut(t *testing.T) {
	var small, big strings.Builder
	small.WriteString("auto - Auto (default)\nmodel-a - Model A\nmodel-a-fast - Model A Fast\n")
	if got := outputModels(small.String()); len(got) != 3 {
		t.Fatalf("room left: %d models, want 3 (the fast one stays, a launch can name it)", len(got))
	}
	big.WriteString("auto - Auto (default)\n")
	for i := 0; i < contract.MaxModels; i++ {
		fmt.Fprintf(&big, "model-%d - Model %d\nmodel-%d-fast - Model %d Fast\n", i, i, i, i)
	}
	got := outputModels(big.String())
	if len(got) != contract.MaxModels {
		t.Fatalf("%d models, want %d", len(got), contract.MaxModels)
	}
	for _, m := range got {
		if strings.HasSuffix(m.ID, "-fast") {
			t.Fatalf("a fast variant survived the cut: %s", m.ID)
		}
	}
	if got[0].ID != "auto" || got[len(got)-1].ID != fmt.Sprintf("model-%d", contract.MaxModels-2) {
		t.Fatalf("order lost: first %s last %s", got[0].ID, got[len(got)-1].ID)
	}
}

func TestRefreshModelsForgetsTheCache(t *testing.T) {
	a := &Agent{}
	a.modelsRead = []contract.CatalogModel{{ID: "auto"}}
	a.modelsTriedAt = time.Now()
	a.RefreshModels()
	if len(a.modelsRead) != 0 || !a.modelsTriedAt.IsZero() {
		t.Fatalf("cache kept: %+v %v", a.modelsRead, a.modelsTriedAt)
	}
}
