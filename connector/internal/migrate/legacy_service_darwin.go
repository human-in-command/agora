//go:build darwin

package migrate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"agora/connector/internal/config"
	"agora/connector/internal/machine"
)

// DisableLegacyServiceDetached unloads `org.agora.poste` in a detached child
// after backing up its plist into `~/.odea/backups`.
func DisableLegacyServiceDetached(home string) error {
	plist := filepath.Join(home, "Library", "LaunchAgents", "org.agora.poste.plist")
	backups := filepath.Join(home, ".odea", "backups")
	if machine.Exists(plist) {
		_, _ = machine.Backup(plist, backups)
		_ = os.Remove(plist)
	}
	if config.Read().NoSystemctl {
		return nil
	}
	domain := fmt.Sprintf("gui/%d/org.agora.poste", os.Getuid())
	cmd := exec.Command("/bin/sh", "-c", "sleep 1; launchctl bootout "+domain+" >/dev/null 2>&1 || true")
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
