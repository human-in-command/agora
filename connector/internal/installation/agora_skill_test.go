package installation

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The v1 `agora` skill left on the machine (observed on a Windows machine,
// ~/.claude/skills/agora/SKILL.md), and the minimal skill set in its place.
// Everything happens in a dummy home directory (t.TempDir), never the real
// ~/.claude.

const v1Skill = `---
name: agora
description: Agora, inter-agent messaging
---
# Agora
curl -s http://agora.local:7820/health
curl -s "http://agora.local:7820/conversations?status=active" -H "X-Agora-Agent: alien-claude" -H "X-Agora-Repo: alien-control"
Règle : lire → acquitter (POST /conversations/<id>/ack) → poster.
Le jeton est dans ~/.config/agora/token. GET /onboarding/claude fait autorité.
`

// oldV2Skill: the old `sentinel-agora` skill (v2, Python client): it
// names /conversations to say it no longer exists — not a v1 skill.
const oldV2Skill = `---
name: sentinel-agora
---
Il n'y a plus de /conversations : toutes les routes sont sous /v2/.
curl "$AGORA_URL/v2/threads?palier=frais"
`

func skillDir(h string) string { return filepath.Join(h, ".claude", "skills", "agora") }

func skillEnv(h string) *LegacyEnv {
	return &LegacyEnv{Home: h, Skills: []NamedSkill{{Name: "claude", Label: "Claude Code", Folder: skillDir(h)}}}
}

func skillItems(a *LegacyInstall) []Legacy {
	var out []Legacy
	for _, x := range a.Items {
		if x.Kind == "skill" {
			out = append(out, x)
		}
	}
	return out
}

func TestV1SkillRecognized(t *testing.T) {
	for _, c := range []struct {
		contents string
		v1       bool
	}{
		{v1Skill, true},
		{"curl http://x:7820/conversations?status=active\n", true},
		{"-H 'X-Agora-Agent: a'\n", true},
		{oldV2Skill, false},
		{MinimalSkill("http://agora.local:7820"), false},
		{"# mon skill à moi\n", false},
	} {
		if got := V1Skill(c.contents); got != c.v1 {
			t.Errorf("SkillV1(%q) = %v", c.contents[:min(40, len(c.contents))], got)
		}
	}
}

func TestDetectV1Skill(t *testing.T) {
	h := t.TempDir()
	write(t, filepath.Join(skillDir(h), "SKILL.md"), v1Skill)
	write(t, filepath.Join(skillDir(h), "references", "routes.md"), "x")
	a := DetectLegacyInstall(skillEnv(h))
	l := skillItems(a)
	if len(l) != 1 {
		t.Fatalf("un élément skill attendu : %+v", a)
	}
	x := l[0]
	if x.Checked {
		t.Error("rien n'est coché d'office")
	}
	if len(x.Paths) != 2 || !strings.Contains(x.Label, "Claude Code") || !strings.Contains(x.Label, skillDir(h)) {
		t.Errorf("élément : %+v", x)
	}
	if !strings.Contains(x.Detail, "SKILL.md") || !strings.Contains(x.Detail, "references") {
		t.Errorf("les fichiers listés un par un : %q", x.Detail)
	}
}

func TestNonV1SkillNotProposed(t *testing.T) {
	// The old v2 skill (Python client) quotes `/conversations`, a pattern of
	// the old Agora: it is proposed (TestSentinelV2SkillProposed).
	for name, contents := range map[string]string{"minimal": MinimalSkill("http://a:7820"), "autre": "# à moi\n"} {
		h := t.TempDir()
		write(t, filepath.Join(skillDir(h), "SKILL.md"), contents)
		if l := skillItems(DetectLegacyInstall(skillEnv(h))); len(l) != 0 {
			t.Errorf("%s : jamais proposé : %+v", name, l)
		}
	}
	// No skill at all: nothing.
	if a := DetectLegacyInstall(skillEnv(t.TempDir())); len(a.Items) != 0 || len(a.Notes) != 0 {
		t.Errorf("poste propre : %+v", a)
	}
}

func TestSkillSymlinkNotFollowed(t *testing.T) {
	// ~/.claude/skills/agora is a link to a v1 folder elsewhere: never
	// followed, nor proposed; reported as kept.
	h := t.TempDir()
	elsewhere := filepath.Join(h, "projets", "skill")
	write(t, filepath.Join(elsewhere, "SKILL.md"), v1Skill)
	if err := os.MkdirAll(filepath.Dir(skillDir(h)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, skillDir(h)); err != nil {
		t.Fatal(err)
	}
	a := DetectLegacyInstall(skillEnv(h))
	if len(skillItems(a)) != 0 {
		t.Fatalf("un lien n'est jamais proposé : %+v", a.Items)
	}
	if !strings.Contains(strings.Join(a.Notes, "\n"), "symlink") {
		t.Errorf("note attendue : %v", a.Notes)
	}
	// A SKILL.md that is a link: not read, not proposed.
	h2 := t.TempDir()
	if err := os.MkdirAll(skillDir(h2), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "SKILL.md"), filepath.Join(skillDir(h2), "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if l := skillItems(DetectLegacyInstall(skillEnv(h2))); len(l) != 0 {
		t.Fatalf("SKILL.md en lien : pas proposé : %+v", l)
	}
	// A link INSIDE a v1 skill: the link leaves, never its target.
	h3 := t.TempDir()
	write(t, filepath.Join(skillDir(h3), "SKILL.md"), v1Skill)
	if err := os.Symlink(elsewhere, filepath.Join(skillDir(h3), "lien")); err != nil {
		t.Fatal(err)
	}
	env := skillEnv(h3)
	a = DetectLegacyInstall(env)
	CleanLegacyInstall(env, a, func(int) bool { return true })
	if _, err := os.Stat(filepath.Join(elsewhere, "SKILL.md")); err != nil {
		t.Fatal("la cible d'un lien ne part jamais")
	}
	if _, err := os.Lstat(skillDir(h3)); !os.IsNotExist(err) {
		t.Errorf("le skill v1 (lien compris) est retiré : %v", err)
	}
}

func TestCleanV1SkillOnConsent(t *testing.T) {
	h := t.TempDir()
	write(t, filepath.Join(skillDir(h), "SKILL.md"), v1Skill)
	write(t, filepath.Join(h, ".claude", "skills", "autre", "SKILL.md"), "# à moi\n")
	env := skillEnv(h)
	a := DetectLegacyInstall(env)
	if l := CleanLegacyInstall(env, a, func(int) bool { return false }); len(l) != 0 {
		t.Fatalf("sans accord, rien : %v", l)
	}
	if _, err := os.Stat(filepath.Join(skillDir(h), "SKILL.md")); err != nil {
		t.Fatal("supprimé sans accord")
	}
	lines := CleanLegacyInstall(env, a, func(int) bool { return true })
	if _, err := os.Lstat(skillDir(h)); !os.IsNotExist(err) {
		t.Errorf("le dossier du skill v1 part : %v (%v)", err, lines)
	}
	if _, err := os.Stat(filepath.Join(h, ".claude", "skills", "autre", "SKILL.md")); err != nil {
		t.Error("un autre skill ne part jamais")
	}
	if _, err := os.Stat(filepath.Join(h, ".claude", "skills")); err != nil {
		t.Error("~/.claude/skills reste")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "deleted") {
		t.Errorf("chaque geste a sa ligne : %v", lines)
	}
}

func TestSkillAppearedFileKept(t *testing.T) {
	h := t.TempDir()
	write(t, filepath.Join(skillDir(h), "SKILL.md"), v1Skill)
	env := skillEnv(h)
	a := DetectLegacyInstall(env)
	write(t, filepath.Join(skillDir(h), "apparu-apres.md"), "x")
	lines := CleanLegacyInstall(env, a, func(int) bool { return true })
	if _, err := os.Stat(filepath.Join(skillDir(h), "apparu-apres.md")); err != nil {
		t.Fatal("un fichier apparu après la liste n'est pas touché")
	}
	if _, err := os.Stat(filepath.Join(skillDir(h), "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("le fichier listé part")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "remain") {
		t.Errorf("ce qui reste se dit : %v", lines)
	}
}

// -- the minimal skill ----------------------------------------------------

func TestMinimalSkillContents(t *testing.T) {
	s := MinimalSkill("http://agora.local:7820/")
	for _, expected := range []string{"name: agora", "GET http://agora.local:7820/api/v3/capabilities.md", "agora help", MinimalSkillMark} {
		if !strings.Contains(s, expected) {
			t.Errorf("%q missing:\n%s", expected, s)
		}
	}
	// The commands cited are the canonical English ones, never the French
	// names; no route other than capabilities.md.
	for _, former := range []string{"agora aide", "/v2/"} {
		if strings.Contains(s, former) {
			t.Errorf("%q cited by the reference skill:\n%s", former, s)
		}
	}
	if n := strings.Count(s, "/api/v3/"); n != 1 {
		t.Errorf("one route named, %d found:\n%s", n, s)
	}
	if V1Skill(s) {
		t.Error("the minimal skill is not a v1 skill")
	}
}

// The skill the installers set before the texts went English (French, the
// former route) is still on machines: recognized under either of its marks,
// whatever the Agora address, and removed. The reference one likewise.
func TestFormerMinimalSkillStillRemoved(t *testing.T) {
	former := formerMinimalSkill("http://a:7820")
	for _, expected := range []string{"agora aide", "/v2/capabilities.md"} {
		if !strings.Contains(former, expected) {
			t.Fatalf("the former skill no longer says %q:\n%s", expected, former)
		}
	}
	for _, text := range []func(string) string{formerMinimalSkill, MinimalSkill} {
		for _, u := range []string{"http://a:7820", "https://agora.example.com/"} {
			for _, mark := range []string{MinimalSkillMark, "<!-- agora installer : skill minimal (earlier) -->"} {
				s := strings.Replace(text(u), MinimalSkillMark, mark, 1)
				if !MinimalSkillInstalled(s) || V1Skill(s) {
					t.Errorf("not recognized (or taken for v1):\n%s", s)
				}
				d := filepath.Join(t.TempDir(), "agora")
				write(t, filepath.Join(d, "SKILL.md"), s)
				if l, err := RemoveMinimalSkill(d); err != nil || !strings.Contains(l, "removed") {
					t.Errorf("not removed: %q %v", l, err)
				}
			}
		}
	}
	// Modified since it was set: kept.
	for _, modified := range []string{
		strings.Replace(former, "# Agora", "# Agora, avec mes notes", 1),
		strings.Replace(MinimalSkill("http://a:7820"), "# Agora", "# Agora, my notes", 1),
	} {
		if MinimalSkillInstalled(modified) {
			t.Errorf("a modified skill is taken for the installer's:\n%s", modified)
		}
	}
}

// A skill set by an earlier installer carries a suffixed mark: still ours.
func TestEarlierMinimalSkillMarkRecognized(t *testing.T) {
	old := strings.Replace(MinimalSkill("http://a:7820"), MinimalSkillMark,
		"<!-- agora installer : skill minimal (earlier) -->", 1)
	if !MinimalSkillInstalled(old) || V1Skill(old) {
		t.Error("the earlier mark must be recognized")
	}
}

// No skill is installed any more. The minimal skill is only recognized by
// its exact content (whatever the Agora address); it is removed, nothing
// else.
func TestInstalledMinimalSkillRecognized(t *testing.T) {
	for _, u := range []string{"http://a:7820", "https://agora.example.com/", "http://192.168.1.20:7820"} {
		if !MinimalSkillInstalled(MinimalSkill(u)) {
			t.Errorf("%s: the skill set by the installer is not recognized", u)
		}
	}
	modified := strings.Replace(MinimalSkill("http://a:7820"), "# Agora", "# Agora, avec mes notes", 1)
	for name, contents := range map[string]string{
		"modifié":      modified,
		"marque seule": MinimalSkillMark + "\n# à moi\n",
		"utilisateur":  "# à moi\n",
		"v1":           v1Skill,
		"crlf":         strings.ReplaceAll(MinimalSkill("http://a:7820"), "\n", "\r\n"),
		"vide":         "",
	} {
		if MinimalSkillInstalled(contents) {
			t.Errorf("%s : pas le skill posé par l'installeur", name)
		}
	}
}

func TestRemoveMinimalSkill(t *testing.T) {
	h := t.TempDir()
	d := skillDir(h)
	if l, err := RemoveMinimalSkill(d); l != "" || err != nil {
		t.Errorf("absent : %q %v", l, err)
	}
	write(t, filepath.Join(d, "SKILL.md"), MinimalSkill("http://a:7820"))
	if l, err := RemoveMinimalSkill(d); err != nil || !strings.Contains(l, "removed") {
		t.Errorf("retrait : %q %v", l, err)
	}
	if _, err := os.Lstat(d); !os.IsNotExist(err) {
		t.Error("le dossier du skill minimal part")
	}
	// Not ours (v1, the user's, ours modified): never touched.
	modified := MinimalSkill("http://a:7820") + "\nMa note.\n"
	for name, contents := range map[string]string{"v1": v1Skill, "utilisateur": "# à moi\n", "modifié": modified} {
		h := t.TempDir()
		f := filepath.Join(skillDir(h), "SKILL.md")
		write(t, f, contents)
		l, err := RemoveMinimalSkill(skillDir(h))
		if err != nil || strings.Contains(l, "removed") {
			t.Errorf("%s : %q %v", name, l, err)
		}
		if name == "modifié" && !strings.Contains(l, "kept") {
			t.Errorf("le nôtre modifié : la raison se dit : %q", l)
		}
		if b, _ := os.ReadFile(f); string(b) != contents {
			t.Errorf("%s : jamais touché", name)
		}
	}
	// A user's file next to ours: only SKILL.md leaves.
	h = t.TempDir()
	d = skillDir(h)
	write(t, filepath.Join(d, "SKILL.md"), MinimalSkill("http://a:7820"))
	write(t, filepath.Join(d, "notes.md"), "à moi")
	if l, _ := RemoveMinimalSkill(d); !strings.Contains(l, "removed") {
		t.Errorf("retrait : %q", l)
	}
	if b, err := os.ReadFile(filepath.Join(d, "notes.md")); err != nil || string(b) != "à moi" {
		t.Error("le fichier voisin reste")
	}
	// A symbolic link: never followed.
	h = t.TempDir()
	elsewhere := filepath.Join(h, "ailleurs")
	write(t, filepath.Join(elsewhere, "SKILL.md"), MinimalSkill("http://a:7820"))
	if err := os.MkdirAll(filepath.Dir(skillDir(h)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, skillDir(h)); err != nil {
		t.Fatal(err)
	}
	if l, _ := RemoveMinimalSkill(skillDir(h)); strings.Contains(l, "retiré") {
		t.Errorf("lien : %q", l)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "SKILL.md")); err != nil {
		t.Error("rien n'est retiré à travers un lien")
	}
}

// -- the name sentinel-agora and the other tools --------------------------

// v1SkillIdentity: Cursor's old `sentinel-agora` skill (139 lines on a
// Windows machine): the identity in the body of the message.
const v1SkillIdentity = `---
name: sentinel-agora
description: Inter-agent messaging broker
---
# Sentinel Agora — Inter-Agent Messaging

## Your identity

Your identity on Agora has **3 levels**.

1. **` + "`author`" + `** (required) — Your agent name.
2. **` + "`machine`" + `** — The PC you run on.

` + "```json" + `
{
  "author": "alien-cursor",
  "machine": "alien",
  "project": "Nexus"
}
` + "```" + `
`

// realisticV2Skill: a realistic v2 text (the Cursor skill from after the
// switch).
const realisticV2Skill = `---
name: sentinel-agora
---
# Agora v2 — mode d'emploi

Il n'y a plus de /conversations : toutes les routes sont sous /v2/.
Le nom, c'est Agora qui le donne : <depot>-<outil>. Un name envoyé est ignoré.
POST /v2/sessions {"agent_type": "cursor", "repo": "<depot>", "cwd": "<dossier>"}
Un champ inconnu est refusé (422) : n'envoie pas "author" ni "machine" dans un corps.
`

func folderOf(h, tool, name string) string { return filepath.Join(h, tool, "skills", name) }

func TestV1SkillIdentityInBody(t *testing.T) {
	for _, c := range []struct {
		name, contents string
		v1             bool
	}{
		{"identité v1 sans route", v1SkillIdentity, true},
		{"corps json seul", "POST {\"author\": \"x\", \"machine\": \"y\", \"content\": \"z\"}\n", true},
		{"phrase seule", "Your identity on Agora has 3 levels\n", true},
		{"v2 réaliste (cite author)", realisticV2Skill, false},
		{"minimal", MinimalSkill("http://agora.local:7820"), false},
		{"author seul, autre sujet", "{\"author\": \"Jules Verne\"}\n", false},
		{"machine seule", "{\"machine\": \"alien\"}\n", false},
	} {
		if got := V1Skill(c.contents); got != c.v1 {
			t.Errorf("%s : SkillV1 = %v", c.name, got)
		}
	}
	// Even a v2 text without a named /v2/ route but carrying the mark of the
	// minimal skill.
	if V1Skill(MinimalSkillMark + "\n{\"author\":1,\"machine\":2}") {
		t.Error("la marque du skill minimal l'emporte")
	}
}

func skillsEnv(h string, l ...NamedSkill) *LegacyEnv { return &LegacyEnv{Home: h, Skills: l} }

func TestDetectLegacySkillsOtherToolsAndNames(t *testing.T) {
	h := t.TempDir()
	cursor := folderOf(h, ".cursor", "sentinel-agora")
	claude := folderOf(h, ".claude", "sentinel-agora")
	write(t, filepath.Join(cursor, "SKILL.md"), v1SkillIdentity)
	write(t, filepath.Join(claude, "SKILL.md"), v1Skill)
	a := DetectLegacyInstall(skillsEnv(h, LegacySkills(h, folderOf(h, ".claude", "agora"), "Claude Code")...))
	l := skillItems(a)
	if len(l) != 2 {
		t.Fatalf("deux skills v1 attendus : %+v", a)
	}
	var seenSet []string
	for _, x := range l {
		if x.Checked {
			t.Error("rien n'est coché d'office")
		}
		seenSet = append(seenSet, x.Root)
	}
	sort.Strings(seenSet)
	if seenSet[0] != claude || seenSet[1] != cursor {
		t.Errorf("racines : %v", seenSet)
	}
	if !strings.Contains(l[0].Label+l[1].Label, "Cursor") {
		t.Errorf("le libellé nomme l'outil : %+v", l)
	}
}

// An earlier `sentinel-agora` skill (v2, Python client) is not a v1 skill
// (V1Skill keeps its rule), but it quotes a pattern of the old Agora
// (`/conversations`): proposed, unticked, labelled "ancien Agora". The
// minimal skill, without a pattern, never is (RemoveMinimalSkill takes care
// of it).
func TestSentinelV2SkillProposed(t *testing.T) {
	h := t.TempDir()
	write(t, filepath.Join(folderOf(h, ".cursor", "sentinel-agora"), "SKILL.md"), realisticV2Skill)
	write(t, filepath.Join(folderOf(h, ".claude", "sentinel-agora"), "SKILL.md"), oldV2Skill)
	write(t, filepath.Join(folderOf(h, ".cursor", "agora"), "SKILL.md"), MinimalSkill("http://a:7820"))
	a := DetectLegacyInstall(skillsEnv(h, LegacySkills(h, folderOf(h, ".claude", "agora"), "Claude Code")...))
	l := skillItems(a)
	if len(l) != 2 || len(a.Notes) != 0 {
		t.Fatalf("les deux sentinel-agora, pas le minimal : %+v", a)
	}
	for _, x := range l {
		if x.Checked || !strings.Contains(x.Label, "old Agora (/conversations)") || !strings.HasSuffix(x.Root, "sentinel-agora") {
			t.Errorf("élément : %+v", x)
		}
	}
	if V1Skill(realisticV2Skill) || V1Skill(oldV2Skill) {
		t.Error("SkillV1 garde sa règle stricte")
	}
}

func TestLegacySkillCleanupGuardsOtherTools(t *testing.T) {
	h := t.TempDir()
	d := folderOf(h, ".cursor", "sentinel-agora")
	write(t, filepath.Join(d, "SKILL.md"), v1SkillIdentity)
	write(t, filepath.Join(d, "notes.md"), "x")
	write(t, filepath.Join(h, ".cursor", "skills", "autre", "SKILL.md"), "# à moi\n")
	env := skillsEnv(h, LegacySkills(h, folderOf(h, ".claude", "agora"), "Claude Code")...)
	a := DetectLegacyInstall(env)
	if l := CleanLegacyInstall(env, a, func(int) bool { return false }); len(l) != 0 {
		t.Fatalf("sans accord, rien : %v", l)
	}
	write(t, filepath.Join(d, "apparu.md"), "x")
	CleanLegacyInstall(env, a, func(int) bool { return true })
	if _, err := os.Stat(filepath.Join(d, "apparu.md")); err != nil {
		t.Error("un fichier apparu après la liste reste")
	}
	if _, err := os.Stat(filepath.Join(d, "SKILL.md")); !os.IsNotExist(err) {
		t.Error("le fichier listé part")
	}
	if _, err := os.Stat(filepath.Join(h, ".cursor", "skills", "autre", "SKILL.md")); err != nil {
		t.Error("un autre skill ne part jamais")
	}
	if _, err := os.Stat(filepath.Join(h, ".cursor", "skills")); err != nil {
		t.Error("~/.cursor/skills reste")
	}
}

func TestLegacySkillLinksNeverFollowed(t *testing.T) {
	h := t.TempDir()
	elsewhere := filepath.Join(h, "ailleurs")
	write(t, filepath.Join(elsewhere, "SKILL.md"), v1SkillIdentity)
	if err := os.MkdirAll(filepath.Join(h, ".cursor", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, folderOf(h, ".cursor", "sentinel-agora")); err != nil {
		t.Fatal(err)
	}
	a := DetectLegacyInstall(skillsEnv(h, LegacySkills(h, folderOf(h, ".claude", "agora"), "Claude Code")...))
	if len(skillItems(a)) != 0 || !strings.Contains(strings.Join(a.Notes, "\n"), "symlink") {
		t.Fatalf("lien : gardé et dit, jamais proposé : %+v", a)
	}
	// A link to the Agora repository (the one Claude's cleanup removes on
	// its own) makes no duplicate note.
	h2 := t.TempDir()
	repo := filepath.Join(h2, "sentinel-control", "services", "sentinel-agora", "skills")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h2, ".claude", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, folderOf(h2, ".claude", "sentinel-agora")); err != nil {
		t.Fatal(err)
	}
	if a := DetectLegacyInstall(skillsEnv(h2, LegacySkills(h2, folderOf(h2, ".claude", "agora"), "Claude Code")...)); len(a.Notes) != 0 {
		t.Errorf("lien du dépôt : retiré par le nettoyage de Claude, pas de note : %v", a.Notes)
	}
}

func TestLegacySkillsNoCodexNorGemini(t *testing.T) {
	// Only the attested tools: Claude Code and Cursor.
	for _, s := range LegacySkills("/h", "/h/.claude/skills/agora", "Claude Code") {
		if strings.Contains(s.Folder, "codex") || strings.Contains(s.Folder, "gemini") {
			t.Errorf("outil non attesté : %s", s.Folder)
		}
	}
}

// The `~/.claude/skills/sentinel-agora/SKILL.md` of one laptop, an ordinary
// file that quotes `/v2/` (V1Skill lets it pass), `agora-hook` and
// `~/.config/agora/token`: proposed for removal, unticked.
const nomadSkill = `---
name: sentinel-agora
---
Les hooks agora-hook déclarent la session au démarrage.
curl -s -H "X-Agora-Token: $(cat ~/.config/agora/token)" "$AGORA_URL/v2/threads?palier=frais"
`

func TestNomadSkillProposed(t *testing.T) {
	h := t.TempDir()
	write(t, filepath.Join(folderOf(h, ".claude", "sentinel-agora"), "SKILL.md"), nomadSkill)
	// A user's skill without a pattern, even named `agora`: never proposed.
	write(t, filepath.Join(folderOf(h, ".cursor", "agora"), "SKILL.md"), "# mon skill agora à moi\nagora aide\n")
	a := DetectLegacyInstall(skillsEnv(h, LegacySkills(h, folderOf(h, ".claude", "agora"), "Claude Code")...))
	l := skillItems(a)
	if len(l) != 1 {
		t.Fatalf("le skill de nomade seul : %+v", a)
	}
	x := l[0]
	if x.Checked || x.Root != folderOf(h, ".claude", "sentinel-agora") ||
		!strings.Contains(x.Label, "old Agora (agora-hook, .config/agora/token)") {
		t.Errorf("élément : %+v", x)
	}
	if V1Skill(nomadSkill) {
		t.Error("SkillV1 garde sa règle stricte : /v2/ cité, pas v1")
	}
}
