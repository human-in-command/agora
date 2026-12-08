package claude

import "path/filepath"

// AgoraSkillDir: contract.AgoraSkill.
func (c *Claude) AgoraSkillDir() string {
	return filepath.Join(c.root, "skills", "agora")
}

// SkillDirs: contract.SkillsRead — the skills Claude Code reads,
// `<configuration directory>/skills/<name>/SKILL.md`.
func (c *Claude) SkillDirs() []string {
	return []string{filepath.Join(c.root, "skills")}
}
