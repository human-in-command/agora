package installation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/machine"
)

// The instruction files of repositories that still describe Agora v1 (found
// in one repository's AGENTS.md). Read only; everything happens in dummy
// repositories (t.TempDir).

const v1Agents = `# AGENTS.md
Agora : s'identifier uniquement par l'en-tête X-Agora-Agent: alien-claude.
curl http://agora.local:7820/conversations?status=active
`

func writeInstructions(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ownAgents: a current guide, without a pattern of the old Agora.
const ownAgents = `# AGENTS.md
Agora : agora aide ; l'API est sous /v2/ (GET /v2/capabilities.md).
`

func TestListInstructions(t *testing.T) {
	d := t.TempDir()
	a, b, c := filepath.Join(d, "a"), filepath.Join(d, "b"), filepath.Join(d, "c")
	writeInstructions(t, filepath.Join(a, "AGENTS.md"), v1Agents)
	writeInstructions(t, filepath.Join(a, ".claude", "CLAUDE.md"), v1Agents)
	writeInstructions(t, filepath.Join(a, "CLAUDE.md"), ownAgents)
	writeInstructions(t, filepath.Join(b, "AGENTS.md"), ownAgents)
	writeInstructions(t, filepath.Join(c, "GEMINI.md"), v1Agents)
	writeInstructions(t, filepath.Join(c, "README.md"), v1Agents) // not an instruction file
	got := ListInstructions([]string{a, b, c, a, filepath.Join(d, "absent")}, d)
	const end = " l. 2, 3: describes legacy Agora (X-Agora-Agent, /conversations), review recommended"
	want := []string{
		filepath.Join(a, "AGENTS.md") + end,
		filepath.Join(a, ".claude", "CLAUDE.md") + end,
		filepath.Join(c, "GEMINI.md") + end,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%q, attendu %q", got, want)
	}
}

func TestListInstructionsLinkNeverFollowed(t *testing.T) {
	d := t.TempDir()
	repo := filepath.Join(d, "depot")
	writeInstructions(t, filepath.Join(d, "ailleurs", "v1.md"), v1Agents)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d, "ailleurs", "v1.md"), filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Skip("liens symboliques indisponibles :", err)
	}
	if got := ListInstructions([]string{repo}, d); len(got) != 0 {
		t.Errorf("un lien a été suivi : %q", got)
	}
}

// Read only: the repository can be read only, and nothing changes in it.
func TestListInstructionsReadOnly(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "AGENTS.md")
	writeInstructions(t, f, v1Agents)
	if err := os.Chmod(f, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d, 0o755)
	before, _ := os.Stat(f)
	if got := ListInstructions([]string{d}, d); len(got) != 1 {
		t.Fatalf("%q", got)
	}
	after, _ := os.Stat(f)
	b, _ := os.ReadFile(f)
	if string(b) != v1Agents || !after.ModTime().Equal(before.ModTime()) {
		t.Error("le fichier a changé")
	}
	ents, _ := os.ReadDir(d)
	if len(ents) != 1 {
		t.Errorf("fichier créé dans le dépôt : %v", ents)
	}
}

func TestExplicitRepositoriesRetained(t *testing.T) {
	d := t.TempDir()
	repo := filepath.Join(d, "src", "x")
	writeInstructions(t, filepath.Join(repo, "AGENTS.md"), v1Agents)
	conf := load(t, `{"outils":{"claude":{"depots":{"x":`+jsonPath(repo)+`,"absent":`+jsonPath(filepath.Join(d, "nul"))+`}},"zcode":{"depots":{"y":`+jsonPath(d)+`}}}}`)
	got := ExplicitRepositories(conf, map[string]bool{"claude": true})
	if len(got) != 1 || got[0] != machine.RealPath(repo) {
		t.Errorf("%q", got)
	}
}

func jsonPath(p string) string { return `"` + strings.ReplaceAll(p, `\`, `\\`) + `"` }
