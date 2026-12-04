//go:build windows

package installation

// Deferred erasure: a running executable cannot be erased on Windows (the
// one uninstalling, an `agora attendre` watch, a hook shim). A hidden
// `cmd.exe` waits a few seconds for the processes to exit, then erases the
// folder.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"

	"agora/connector/internal/machine"
)

// eraseLater: `rmdir /s /q <folder>` in about 3 s, detached; returns
// the line to say.
func eraseLater(folder string) (string, error) {
	cmd := os.Getenv("ComSpec")
	if cmd == "" {
		cmd = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	c := exec.Command(cmd)
	c.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       machine.DeferredErasureLine(cmd, folder),
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	_ = c.Process.Release()
	return fmt.Sprintf("%s: deletion deferred by a few seconds (files in use)", folder), nil
}
