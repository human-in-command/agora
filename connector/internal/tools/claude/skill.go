package claude

// The former `sentinel-agora` skill (Python client): the welcome sheet and
// `agora aide` replace it (docs/conception-client-go.md). On the original server,
// it was set as a link to the repository, either
// `~/.claude/skills/sentinel-agora` itself, or its `SKILL.md`. Only a link to the
// repository or a broken one is removed: a plain file, or a link elsewhere, is
// not ours. Moved from `installation`: it is a trait of Claude Code (skills), not
// of installation in general; see contract.InstallationCleanup.

import (
	"os"
	"path/filepath"
	"strings"
)

// agoraLinkToRemove: `p` is a broken symbolic link, or one that points into the
// repository's Agora service (`…/services/sentinel-agora/…`). Returns its target.
func agoraLinkToRemove(p string) (string, bool) {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	target, err := os.Readlink(p)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(p); err != nil {
		return target, true // broken
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(filepath.Dir(p), abs)
	}
	abs = filepath.ToSlash(filepath.Clean(abs))
	return target, strings.Contains(abs+"/", "/services/sentinel-agora/")
}

// RemoveAgoraSkill removes the former `sentinel-agora` skill from `claudeDir`
// (Claude Code's configuration directory) if it is a link to the repository or a
// broken one, and returns one line per removal. The `sentinel-agora` directory is
// only removed if it is empty after the removal of its `SKILL.md`.
func RemoveAgoraSkill(claudeDir string) ([]string, error) {
	d := filepath.Join(claudeDir, "skills", "sentinel-agora")
	if target, ok := agoraLinkToRemove(d); ok {
		if err := os.Remove(d); err != nil {
			return nil, err
		}
		return []string{"legacy skill removed: " + d + " (symlink to " + target + ")"}, nil
	}
	f := filepath.Join(d, "SKILL.md")
	target, ok := agoraLinkToRemove(f)
	if !ok {
		return nil, nil
	}
	if err := os.Remove(f); err != nil {
		return nil, err
	}
	out := []string{"legacy skill removed: " + f + " (symlink to " + target + ")"}
	if rest, err := os.ReadDir(d); err == nil && len(rest) == 0 {
		if os.Remove(d) == nil {
			out = append(out, "empty folder removed: "+d)
		}
	}
	return out, nil
}

// CleanInstallation: contract.InstallationCleanup.
func (c *Claude) CleanInstallation() ([]string, error) {
	return RemoveAgoraSkill(c.root)
}

// AgoraSkillDir: contract.AgoraSkill.
func (c *Claude) AgoraSkillDir() string {
	return filepath.Join(c.root, "skills", "agora")
}

// SkillDirs: contract.SkillsRead — the skills Claude Code reads,
// `<configuration directory>/skills/<name>/SKILL.md`.
func (c *Claude) SkillDirs() []string {
	return []string{filepath.Join(c.root, "skills")}
}
