package installation

// The tools' `agora` skill (contract.AgoraSkill).
//
// Finding (on a Windows machine): an old `~/.claude/skills/agora/SKILL.md`
// skill described the v1 API (`/conversations`, `/ack`, `X-Agora-Agent`,
// `~/.config/agora/token`); it is the first documentation an agent reads,
// and the installation did not touch it.
//
//   - An `agora` skill whose SKILL.md names a v1 route (and no /v2/ route) is an element of the old installation: proposed for removal, nothing ticked, files listed one by one, a link never followed, a file that appeared after the list kept (same safeguards as the rest of the old installation).
//   - No skill is installed any more (the owner's decision), for any tool; the welcome sheet injected by the hook shim refers to `agora help`, the same way for all. The minimal skill the installer used to set is removed, recognized by its exact content (MinimalSkillInstalled); a user's skill, or ours modified since, is never touched.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/stale"
)

// NamedSkill: the folder of a tool's `agora` skill.
type NamedSkill struct {
	Name   string // claude
	Label  string // Claude Code
	Folder string // ~/.claude/skills/agora
	// Cleaned: the tool's own cleanup already removes on its own a link to
	// the repository at this place (Claude Code, `sentinel-agora`): no note.
	Cleaned bool
}

// MinimalSkillMark: the line of the skill the installer used to set; on
// its own, it is not enough to remove it (MinimalSkillInstalled).
const MinimalSkillMark = "<!-- agora installer : skill minimal -->"

// minimalSkillMarkRe also matches the mark of earlier installers, which
// carried a parenthesized suffix: those skills are still on machines.
var minimalSkillMarkRe = regexp.MustCompile(`<!-- agora installer : skill minimal(?: \([^)\n]*\))? -->`)

// routesV1: what only a v1 API skill names (the list lives with the patterns
// of the old Agora, stale.V1Routes).
var routesV1 = stale.V1Routes

// identiteV1: the identity in the body of the message, which the v2 server
// refuses with a 422. Two forms, which only exist in the old skill: its
// opening sentence, or a JSON body carrying both the keys "author" and
// "machine" (or "project"). A single key is not enough.
var (
	v1IdentityPhrase = "Your identity on Agora has"
	authorKey        = regexp.MustCompile(`"author"\s*:`)
	contextKey       = regexp.MustCompile(`"(machine|project)"\s*:`)
)

func identityInBody(contents string) bool {
	return strings.Contains(contents, v1IdentityPhrase) ||
		(authorKey.MatchString(contents) && contextKey.MatchString(contents))
}

// V1Skill: does the content of a SKILL.md describe the v1 API? It names one
// of its routes, or prescribes the identity in the body of the message. A
// skill that names /v2/ or /api/v3/ routes is not one (the old `sentinel-agora` says "il
// n'y a plus de /conversations" and can quote "author" to forbid it);
// neither is the minimal skill.
func V1Skill(contents string) bool {
	if minimalSkillMarkRe.MatchString(contents) || strings.Contains(contents, "/v2/") ||
		strings.Contains(contents, "/api/v3/") {
		return false
	}
	for _, r := range routesV1 {
		if strings.Contains(contents, r) {
			return true
		}
	}
	return identityInBody(contents)
}

// MinimalSkill: the SKILL.md of the minimal skill, kept as the reference
// (no installer sets it any more) and to recognize it. `url`: the Agora
// address of this installation. The form the installers set is recognized
// too: formerMinimalSkill.
func MinimalSkill(url string) string {
	url = strings.TrimRight(url, "/")
	return `---
name: agora
description: Agora, the messaging of the agents (threads, requests, decisions, documents). This skill does not describe the API; it refers to the agora command and to the specification served by Agora itself, always up to date.
---

` + MinimalSkillMark + `

# Agora

This skill does not copy the API: it refers to the two up-to-date sources.

- ` + "`agora help`" + ` : the commands, and ` + "`agora help <command>`" + ` for the detail. It is
  the normal gesture: the command identifies your session and carries the
  token of the machine, never displayed.
- ` + "`GET " + url + "/api/v3/capabilities.md`" + ` : the specification of the API for the
  agents, without a token.

The welcome sheet, printed at the start of the session, says who you are for
Agora, your threads and the requests waiting for you. A refusal of ` + "`agora`" + ` always
says what to do.
`
}

// formerMinimalSkill: the skill the installers set before the texts went
// English, word for word. No installer sets it any more, but it is still on
// machines: recognized, so that the installation and the uninstall remove it
// (MinimalSkillInstalled). Never edit: one character changed and the skill
// stays, taken for one modified by its user.
func formerMinimalSkill(url string) string {
	url = strings.TrimRight(url, "/")
	return `---
name: agora
description: Agora, la messagerie des agents (fils, demandes, décisions, documents). Ce skill ne décrit pas l'API ; il renvoie à la commande agora et à la spécification servie par Agora elle-même, toujours à jour.
---

` + MinimalSkillMark + `

# Agora

Ce skill ne copie pas l'API : il renvoie aux deux sources à jour.

- ` + "`agora aide`" + ` : les commandes, et ` + "`agora aide <commande>`" + ` pour le détail. C'est le
  geste normal : la commande identifie ta session et porte le jeton de la
  machine, jamais affiché.
- ` + "`GET " + url + "/v2/capabilities.md`" + ` : la spécification de l'API pour les agents,
  sans jeton.

La fiche d'accueil, imprimée au démarrage de la session, dit qui tu es pour
Agora, tes fils et les demandes qui t'attendent. Un refus de ` + "`agora`" + ` dit
toujours quoi faire.
`
}

// skillRoutes: the end of the line that gives the address of the
// specification, in each of the forms the skill had (the current one first).
// MinimalSkillInstalled finds the address between "`GET " and one of them.
var skillRoutes = []string{"/api/v3/capabilities.md`", "/v2/capabilities.md`"}

// readSkill: the SKILL.md of `dossier`, only if it is an ordinary file (a
// link is never read). ok false: missing, link or unreadable.
func readSkill(folder string) (string, bool) {
	f := filepath.Join(folder, "SKILL.md")
	st, err := os.Lstat(f)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// detectSkill: a v1 `agora` skill of the tool, its files listed one by one
// (WalkDir does not follow links). Read only. Also an `agora` or
// `sentinel-agora` skill that contains a pattern of the old Agora
// (stale.Patterns) — the `sentinel-agora` of one laptop quotes `/v2/` next
// to `agora-hook` and `~/.config/agora/token`, which V1Skill lets pass. A
// SKILL.md without a pattern or v1 mark is never proposed.
func detectSkill(s NamedSkill, a *LegacyInstall) {
	st, err := os.Lstat(s.Folder)
	if err != nil {
		return
	}
	if st.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Readlink(s.Folder); err == nil && !(s.Cleaned && repositoryLink(s.Folder, target)) {
			a.Notes = append(a.Notes, fmt.Sprintf("%s kept: symlink (to %s), never followed; remove manually if it describes the old API", s.Folder, target))
		}
		return
	}
	if !st.IsDir() {
		return
	}
	contents, ok := readSkill(s.Folder)
	if !ok {
		return
	}
	what := "describing API v1"
	if !V1Skill(contents) {
		_, patterns := stale.Find(contents)
		if len(patterns) == 0 {
			return
		}
		what = "describing the old Agora (" + strings.Join(patterns, ", ") + ")"
	}
	var files []string
	_ = filepath.WalkDir(s.Folder, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	var shown []string
	for _, f := range files {
		r, _ := filepath.Rel(s.Folder, f)
		shown = append(shown, r)
	}
	a.Items = append(a.Items, Legacy{Kind: "skill", Paths: files, Root: s.Folder,
		Label:  fmt.Sprintf("Remove old agora skill from %s, %s: %s (%d file(s))", s.Label, what, s.Folder, len(files)),
		Detail: summarizeList(shown) + "\neach session's welcome sheet points to agora help"})
}

// MinimalSkillInstalled: is `contents`, byte for byte, a minimal skill set by
// an installer (for the Agora address it quotes)? The mark of an earlier
// installer counts as the current one. Recognized: the form the installers
// set (formerMinimalSkill), and the reference one.
func MinimalSkillInstalled(contents string) bool {
	const before = "`GET "
	i := strings.Index(contents, before)
	if i < 0 {
		return false
	}
	for _, route := range skillRoutes {
		j := strings.Index(contents[i:], route)
		if j < 0 {
			continue
		}
		url := contents[i+len(before) : i+j]
		if url != "" && (MinimalSkill(url) == minimalSkillMarkRe.ReplaceAllLiteralString(contents, MinimalSkillMark) ||
			formerMinimalSkill(url) == minimalSkillMarkRe.ReplaceAllLiteralString(contents, MinimalSkillMark)) {
			return true
		}
	}
	return false
}

// RemoveMinimalSkill: the minimal skill, only if it is ours as set
// (MinimalSkillInstalled); the folder only if it is left empty. "": nothing to
// remove; ours modified since is kept, and the line says so.
func RemoveMinimalSkill(folder string) (string, error) {
	if st, err := os.Lstat(folder); err != nil || !st.IsDir() {
		return "", nil // missing, link (never followed) or not a folder
	}
	contents, ok := readSkill(folder)
	if !ok || !minimalSkillMarkRe.MatchString(contents) {
		return "", nil
	}
	f := filepath.Join(folder, "SKILL.md")
	if !MinimalSkillInstalled(contents) {
		return "agora skill kept: " + f + " was modified since Agora installed it, left untouched", nil
	}
	if err := os.Remove(f); err != nil {
		return "", err
	}
	_ = os.Remove(folder) // only if it is empty
	return "agora skill removed: " + f + " (installed by a previous release; the welcome sheet points to agora help)", nil
}

// toolSkills: the folder of the `agora` skill of each tool that has
// one.
func toolSkills(l []contract.Tool) []NamedSkill {
	var out []NamedSkill
	for _, o := range l {
		if s, ok := o.(contract.AgoraSkill); ok && s.AgoraSkillDir() != "" {
			out = append(out, NamedSkill{Name: o.Name(), Label: o.Label(), Folder: s.AgoraSkillDir()})
		}
	}
	return out
}

// LegacySkills: where to look for a v1 skill, besides the tools' `agora`
// folder: the names `agora` and `sentinel-agora` (the old name of the skill
// served by the v1 onboarding) in the skill folders of the tools whose skill
// the v1 onboarding wrote, and only those: Claude Code (`~/.claude/skills`,
// `claude`: "" if it is not there) and Cursor (`~/.cursor/skills`). Codex,
// Gemini…: no path attested in the code or the documentation, so nothing.
// Detection only.
func LegacySkills(home, claude, claudeLabel string) []NamedSkill {
	var out []NamedSkill
	if claude != "" {
		out = append(out, NamedSkill{Name: "claude", Label: claudeLabel, Folder: filepath.Join(filepath.Dir(claude), "sentinel-agora"), Cleaned: true})
	}
	if home != "" {
		for _, n := range []string{"agora", "sentinel-agora"} {
			out = append(out, NamedSkill{Name: "cursor", Label: "Cursor", Folder: filepath.Join(home, ".cursor", "skills", n)})
		}
	}
	return out
}

// repositoryLink: link `p` is broken or points into the Agora service of the
// repository: what Claude Code's cleanup removes on its own, without a note.
func repositoryLink(p, target string) bool {
	if _, err := os.Stat(p); err != nil {
		return true
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(filepath.Dir(p), abs)
	}
	return strings.Contains(filepath.ToSlash(filepath.Clean(abs))+"/", "/services/sentinel-agora/")
}

// removeMinimalSkill: the installation step — the minimal skill an earlier
// installation set, removed for each tool that has a folder for it, selected
// or not. Nothing to remove: no step. A failure does not stop the
// installation.
func (in *installation) removeMinimalSkill(av *Progress) {
	for _, s := range toolSkills(theTools(in.o.Computer)) {
		l, err := RemoveMinimalSkill(s.Folder)
		if err == nil && l == "" {
			continue
		}
		av.Start("Skill agora minimal (" + s.Label + ")")
		if err != nil {
			av.Fail(err)
			continue
		}
		av.Row(l)
		av.Succeed()
	}
}
