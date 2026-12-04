package stale

// Detection of the files of the old Agora, on fixtures faithful to two real
// findings (the `sentinel-agora` skill of one machine; the `regles.md` of a
// repository). Everything happens in throwaway folders (t.TempDir), never
// the real ~/.claude.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// NomadSkill: the `~/.claude/skills/sentinel-agora/SKILL.md` found on one
// laptop, an ordinary file: it quotes `/v2/` (V1Skill lets it pass),
// `agora-hook`, `curl` and `~/.config/agora/token`.
const NomadSkill = `---
name: sentinel-agora
description: Agora v2, la messagerie des agents
---
# Agora v2

Les hooks agora-hook déclarent la session au démarrage.
curl -s -H "X-Agora-Token: $(cat ~/.config/agora/token)" "$AGORA_URL/v2/threads?palier=frais"
Écrire : curl -s --data-binary @- "$AGORA_URL/v2/threads/<id>/messages"
`

// MediaServerRules: the excerpt of a repository's `AGENT_GUIDES/regles.md`,
// preceded by unrelated lines.
var MediaServerRules = strings.Repeat("règle du dépôt\n", 4) + `## Agora
Identité : le triplet (dépôt, outil, machine).
Lancer agora-watch.sh en fond pour recevoir les messages.
export AGORA_AUTHOR=media-server-claude
Présence : curl http://agora.local:7820/presence?agent=media-server-claude
`

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Skip("liens symboliques indisponibles :", err)
	}
}

func paths(l []Finding) []string {
	var out []string
	for _, p := range l {
		out = append(out, p.Path)
	}
	return out
}

func TestFind(t *testing.T) {
	lines, patterns := Find(MediaServerRules)
	if !reflect.DeepEqual(lines, []int{7, 8, 9}) {
		t.Errorf("lignes : %v", lines)
	}
	if !reflect.DeepEqual(patterns, []string{"agora-watch", "/presence?agent=", "AGORA_AUTHOR"}) {
		t.Errorf("motifs, dans l'ordre de la liste : %v", patterns)
	}
	if l, m := Find("# rien à voir\nagora aide\n"); l != nil || m != nil {
		t.Errorf("rien : %v %v", l, m)
	}
	// MaxLines at most, all the patterns.
	l, _ := Find(strings.Repeat("agora-hook\n", 30))
	if len(l) != MaxLines || l[MaxLines-1] != MaxLines {
		t.Errorf("%v", l)
	}
}

// All the v1 routes of V1Skill are patterns.
func TestV1RoutesArePatterns(t *testing.T) {
	for _, r := range V1Routes {
		if !Contains(r) {
			t.Errorf("%s : pas dans Motifs", r)
		}
	}
}

func TestNomadSkillReported(t *testing.T) {
	h := t.TempDir()
	skills := filepath.Join(h, ".claude", "skills")
	write(t, filepath.Join(skills, "sentinel-agora", "SKILL.md"), NomadSkill)
	got := Skills([]string{skills})
	if len(got) != 1 {
		t.Fatalf("un skill attendu : %+v", got)
	}
	p := got[0]
	want := Finding{Kind: KindSkill, Path: filepath.Join(skills, "sentinel-agora", "SKILL.md"),
		Lines: []int{7, 8}, Patterns: []string{"agora-hook", ".config/agora/token"}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("%+v, attendu %+v", p, want)
	}
}

func TestUserSkills(t *testing.T) {
	h := t.TempDir()
	skills := filepath.Join(h, "skills")
	// A user's skill without a pattern: never reported.
	write(t, filepath.Join(skills, "mon-skill", "SKILL.md"), "---\nname: mon-skill\n---\nagora aide\n")
	// A skill named `agora`, without a pattern: reported (none is installed
	// any more).
	write(t, filepath.Join(skills, "agora", "SKILL.md"), "# Agora\nagora aide\n")
	// A skill with another name that quotes a pattern: reported.
	write(t, filepath.Join(skills, "messagerie", "SKILL.md"), "lancer agora-watch\n")
	// A folder without SKILL.md: nothing.
	write(t, filepath.Join(skills, "vide", "README.md"), "agora-watch\n")
	got := Skills([]string{skills, skills, filepath.Join(h, "absent")})
	want := []string{filepath.Join(skills, "agora", "SKILL.md"), filepath.Join(skills, "messagerie", "SKILL.md")}
	if !reflect.DeepEqual(paths(got), want) {
		t.Fatalf("%v, attendu %v", paths(got), want)
	}
	if got[0].Lines != nil || got[0].Patterns != nil {
		t.Errorf("le skill `agora` sans motif : ni lignes ni motifs : %+v", got[0])
	}
}

func TestSkillLinkNotFollowed(t *testing.T) {
	h := t.TempDir()
	elsewhere := filepath.Join(h, "ailleurs", "sentinel-agora")
	write(t, filepath.Join(elsewhere, "SKILL.md"), NomadSkill)
	skills := filepath.Join(h, "skills")
	// The skill folder is a link.
	link(t, elsewhere, filepath.Join(skills, "sentinel-agora"))
	// The SKILL.md is a link.
	link(t, filepath.Join(elsewhere, "SKILL.md"), filepath.Join(skills, "agora", "SKILL.md"))
	if got := Skills([]string{skills}); len(got) != 0 {
		t.Errorf("un lien a été suivi : %+v", got)
	}
}

// The media-server repository: AGENTS.md imports `@AGENT_GUIDES/regles.md`.
func TestImportedGuideReportedWithItsLines(t *testing.T) {
	h := t.TempDir()
	repo := filepath.Join(h, "projects", "perso", "media-server")
	write(t, filepath.Join(repo, "AGENTS.md"), "# media-server\n\nLes règles : @AGENT_GUIDES/regles.md.\n")
	write(t, filepath.Join(repo, "AGENT_GUIDES", "regles.md"), MediaServerRules)
	got := Guides([]string{repo}, h)
	want := []Finding{{Kind: KindGuide, Path: filepath.Join(repo, "AGENT_GUIDES", "regles.md"), Repository: repo,
		Lines: []int{7, 8, 9}, Patterns: []string{"agora-watch", "/presence?agent=", "AGORA_AUTHOR"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, attendu %+v", got, want)
	}
}

func TestRootAndParentGuides(t *testing.T) {
	h := t.TempDir()
	projects := filepath.Join(h, "projects")
	repo := filepath.Join(projects, "perso", "agora")
	write(t, filepath.Join(repo, ".claude", "CLAUDE.md"), "export AGORA_MUTE=1\n")
	write(t, filepath.Join(repo, "CLAUDE.md"), "agora aide\n")
	// The lobby (`~/projects/AGENTS.md`) is read by all repositories below.
	write(t, filepath.Join(projects, "AGENTS.md"), "en-tête X-Agora-Agent\n")
	// The home directory, excluded.
	write(t, filepath.Join(h, "AGENTS.md"), "agora-relay\n")
	other := filepath.Join(projects, "pro", "x")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	got := Guides([]string{repo, other}, h)
	want := []string{filepath.Join(repo, ".claude", "CLAUDE.md"), filepath.Join(projects, "AGENTS.md")}
	if !reflect.DeepEqual(paths(got), want) {
		t.Fatalf("%v, attendu %v", paths(got), want)
	}
	if got[1].Repository != repo {
		t.Errorf("un parent, une fois, avec le premier dépôt qui l'a trouvé : %+v", got[1])
	}
}

func TestGuideLinkNotFollowed(t *testing.T) {
	h := t.TempDir()
	repo := filepath.Join(h, "depot")
	elsewhere := filepath.Join(h, "ailleurs")
	write(t, filepath.Join(elsewhere, "regles.md"), MediaServerRules)
	// AGENTS.md is a link to an outdated file.
	link(t, filepath.Join(elsewhere, "regles.md"), filepath.Join(repo, "AGENTS.md"))
	// CLAUDE.md imports through a folder that is a link, and a file that is
	// one.
	write(t, filepath.Join(repo, "CLAUDE.md"), "@guides/regles.md\n@lien.md\n")
	link(t, elsewhere, filepath.Join(repo, "guides"))
	link(t, filepath.Join(elsewhere, "regles.md"), filepath.Join(repo, "lien.md"))
	if got := Guides([]string{repo}, h); len(got) != 0 {
		t.Errorf("un lien a été suivi : %+v", got)
	}
}

func TestImportOutsideRepositoryNotFollowed(t *testing.T) {
	h := t.TempDir()
	repo := filepath.Join(h, "depot")
	write(t, filepath.Join(h, "voisin", "regles.md"), MediaServerRules)
	write(t, filepath.Join(h, ".claude", "regles.md"), MediaServerRules)
	write(t, filepath.Join(repo, "AGENTS.md"), "@../voisin/regles.md\n@"+filepath.Join(h, "voisin", "regles.md")+
		"\n@~/.claude/regles.md\n")
	if got := Guides([]string{repo}, h); len(got) != 0 {
		t.Errorf("un import hors du dépôt a été suivi : %+v", got)
	}
}

// One level only; neither code, nor an address.
func TestImportsOneLevel(t *testing.T) {
	h := t.TempDir()
	repo := filepath.Join(h, "depot")
	write(t, filepath.Join(repo, "AGENTS.md"), "@a.md\n")
	write(t, filepath.Join(repo, "a.md"), "@b.md\n")
	write(t, filepath.Join(repo, "b.md"), "agora-watch\n")
	if got := Guides([]string{repo}, h); len(got) != 0 {
		t.Errorf("deux niveaux suivis : %+v", got)
	}
	l := Imports("voir `@x.md` et clara@agora\n```\n@y.md\n```\n(@z.md) puis @w.md,\n")
	if !reflect.DeepEqual(l, []string{"w.md"}) {
		t.Errorf("%v", l)
	}
}

// Read only: the repository can be read only, and nothing changes in it.
func TestReadOnly(t *testing.T) {
	h := t.TempDir()
	repo := filepath.Join(h, "depot")
	f := filepath.Join(repo, "AGENTS.md")
	write(t, f, MediaServerRules)
	before, _ := os.Stat(f)
	if err := os.Chmod(f, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(repo, 0o755)
	if got := Guides([]string{repo}, h); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	after, _ := os.Stat(f)
	b, _ := os.ReadFile(f)
	if string(b) != MediaServerRules || !after.ModTime().Equal(before.ModTime()) {
		t.Error("le fichier a changé")
	}
}
