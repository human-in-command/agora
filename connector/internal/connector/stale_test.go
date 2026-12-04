package connector

// The files of the old Agora in the machine's declaration (`perimes` of each
// installation, the EXACT form the `extra=forbid` server route accepts) and
// in `agora etat`. Throwaway HOME.

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
	"agora/connector/internal/tools/zcode"
)

func writeStale(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func inputOf(t *testing.T, c *Connector, tool string) *pyjson.Object {
	t.Helper()
	for _, x := range bodyInstallations(t, c) {
		if o := pyjson.Obj(x); pyjson.Str(o.Get("outil")) == tool {
			return o
		}
	}
	t.Fatalf("%s non déclaré", tool)
	return nil
}

func TestDeclarationCarriesStale(t *testing.T) {
	c := modelsBench(t)
	h := os.Getenv("HOME")
	skill := filepath.Join(h, ".claude", "skills", "sentinel-agora", "SKILL.md")
	writeStale(t, skill, "---\nname: sentinel-agora\n---\nLes hooks agora-hook, et /v2/.\n")
	repo := filepath.Join(h, "projects", "perso", "media-server")
	rules := filepath.Join(repo, "AGENT_GUIDES", "regles.md")
	writeStale(t, filepath.Join(repo, "AGENTS.md"), "@AGENT_GUIDES/regles.md\n")
	writeStale(t, rules, "x\nexport AGORA_AUTHOR=media-server-claude\n")
	c.repos[claude.Tool] = repos{detail: []machine.Row{{Name: "media-server", Path: repo}}}
	if !c.detectStale() {
		t.Fatal("la première détection change l'état")
	}
	if c.detectStale() {
		t.Error("rien de neuf : pas de changement (pas de redéclaration)")
	}
	l := pyjson.List(inputOf(t, c, claude.Tool).Get("perimes"))
	if len(l) != 2 {
		t.Fatalf("%v", pyjson.Dumps(l, 1))
	}
	s, g := pyjson.Obj(l[0]), pyjson.Obj(l[1])
	if !reflect.DeepEqual(s.Keys(), []string{"genre", "chemin", "depot", "lignes", "motifs"}) {
		t.Errorf("les seuls champs que la route accepte : %v", s.Keys())
	}
	if pyjson.Str(s.Get("genre")) != "skill" || pyjson.Str(s.Get("chemin")) != skill || s.Get("depot") != nil {
		t.Errorf("skill : %s", pyjson.Dumps(s, 0))
	}
	if pyjson.Str(g.Get("genre")) != "guide" || pyjson.Str(g.Get("chemin")) != rules ||
		pyjson.Str(g.Get("depot")) != repo || fmt.Sprint(pyjson.List(g.Get("lignes"))) != "[2]" ||
		fmt.Sprint(pyjson.List(g.Get("motifs"))) != "[AGORA_AUTHOR]" {
		t.Errorf("guide : %s", pyjson.Dumps(g, 0))
	}
	// ZCode does not read ~/.claude/skills and does not have this
	// repository: nothing, but the field leaves (an empty list).
	if z := inputOf(t, c, zcode.Tool).Get("perimes"); z == nil || len(pyjson.List(z)) != 0 {
		t.Errorf("zcode : %s", pyjson.Dumps(z, 0))
	}
	// `agora etat`: the service's view, one file per line.
	lines := StaleLines(ViewFromResponse(c.StaleView()))
	text := strings.Join(lines, "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "Stale on this machine (2)") ||
		!strings.Contains(text, rules+" l. 2: AGORA_AUTHOR (guide, claude-code)") ||
		!strings.Contains(text, skill+" l. 4: agora-hook (skill, claude-code)") {
		t.Errorf("%s", text)
	}
	if got := StaleLines(nil); len(got) != 1 || !strings.Contains(got[0], "none") {
		t.Errorf("%v", got)
	}
}
