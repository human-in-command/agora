//go:build windows

package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideWindow: the trial of the candidate starts without a console, like
// all the connector's Windows spawns (service, discovery, schtasks…) — a
// detached daemon without a console that starts a console child in a changed
// desktop session can fail at the child's DLL initialization
// (STATUS_DLL_INIT_FAILED, 0xc0000142: seen on a Windows machine).
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
