package installation

// The cleanup specific to a tool (formerly `RetirerSkillAgora`, the old
// `sentinel-agora` skill of Claude Code — moved to `tools/claude`).
// `installation` no longer names the tool: it loops over
// `contract.InstallationCleanup`.

import "agora/connector/internal/contract"

// removeSkill: the installation step, displayed only if there is something
// to remove. A failure does not stop the installation.
func (in *installation) removeSkill(av *Progress) {
	for _, o := range theTools(in.o.Computer) {
		n, ok := o.(contract.InstallationCleanup)
		if !ok {
			continue
		}
		lines, err := n.CleanInstallation()
		if err == nil && len(lines) == 0 {
			continue
		}
		av.Start("Ancien skill sentinel-agora")
		for _, l := range lines {
			av.Row(l)
		}
		if err != nil {
			av.Fail(err)
			continue
		}
		av.Succeed()
	}
}
