//go:build linux

package migrate

import (
	"os"
	"os/exec"
	"syscall"

	"agora/connector/internal/config"
)

// DisableLegacyServiceDetached schedules `systemctl --user disable --now agora.service`
// in a detached child process so stopping `agora.service` never interrupts the
// final return of the migrating connector process.
func DisableLegacyServiceDetached(_ string) error {
	if config.Read().NoSystemctl {
		return nil
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 1; systemctl --user disable --now agora.service >/dev/null 2>&1 || true")
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}
