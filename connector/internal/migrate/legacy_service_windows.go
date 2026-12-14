//go:build windows

package migrate

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"

	"agora/connector/internal/config"
)

// DisableLegacyServiceDetached stops and deletes the legacy scheduled task
// "Agora" after a short delay, leaving `%USERPROFILE%\.agora` intact for rollback.
func DisableLegacyServiceDetached(_ string) error {
	if config.Read().NoSystemctl {
		return nil
	}
	cmd := exec.Command("cmd.exe", "/C",
		"ping -n 3 127.0.0.1 >NUL & schtasks /End /TN Agora >NUL 2>&1 & schtasks /Delete /TN Agora /F >NUL 2>&1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd.Start()
}
