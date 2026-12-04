package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The former skill: removed if it is a link to the repository or a broken one;
// never a plain file nor a link elsewhere.
func TestRemoveAgoraSkill(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "sentinel-control", "services", "sentinel-agora", "sentinel_agora", "skills", "claude")
	elsewhere := filepath.Join(root, "ailleurs")
	for _, d := range []string{repo, elsewhere} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put := func(t *testing.T, shape string) (claude, skill string) {
		claude = t.TempDir()
		skill = filepath.Join(claude, "skills", "sentinel-agora")
		mk := func(p, target string) {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		}
		switch shape {
		case "dossier-lien-depot":
			mk(skill, repo)
		case "fichier-lien-depot": // the shape on the original server
			mk(filepath.Join(skill, "SKILL.md"), filepath.Join(repo, "SKILL.md"))
		case "fichier-lien-casse":
			mk(filepath.Join(skill, "SKILL.md"), filepath.Join(root, "disparu", "SKILL.md"))
		case "dossier-lien-ailleurs":
			mk(skill, elsewhere)
		case "fichier-ordinaire":
			if err := os.MkdirAll(skill, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	for _, c := range []struct {
		shape   string
		removed bool
	}{
		{"dossier-lien-depot", true}, {"fichier-lien-depot", true}, {"fichier-lien-casse", true},
		{"dossier-lien-ailleurs", false}, {"fichier-ordinaire", false}, {"absent", false},
	} {
		t.Run(c.shape, func(t *testing.T) {
			claude, skill := put(t, c.shape)
			lines, err := RemoveAgoraSkill(claude)
			if err != nil {
				t.Fatal(err)
			}
			_, errL := os.Lstat(skill)
			departed := os.IsNotExist(errL)
			if c.removed != (len(lines) > 0) || (c.shape != "absent" && departed != c.removed) {
				t.Fatalf("lignes %q, skill parti %v", lines, departed)
			}
			if c.removed && !strings.Contains(lines[0], "legacy skill removed") {
				t.Fatalf("ligne : %q", lines[0])
			}
		})
	}
	// the source in the repository is never touched
	if _, err := os.Stat(filepath.Join(repo, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}
