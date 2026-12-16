//go:build windows

package opencode

// The process tree of a turn on Windows: powershell, then the CLI's node and its
// worker (measured). machine.Stop is not ported there (TerminateProcess does
// not kill children): `taskkill /T /F` on the turn's pid, which is ours and has
// not been waited for (it cannot have been reused).

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func prepareTree(c *exec.Cmd) { hideWindow(c) }

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// reapChild: not ported — on Windows the update stops the service (the
// manager restarts a new process, not the same pid): a re-adopted turn is never
// the connector's child there, only the probe follows it.
func reapChild(int) error { return errors.New("no child to reap on Windows") }

// waitWriters: the leader wrote its result before exiting (Wait
// returned). On Windows the turn has no group to probe.
func waitWriters(int) {}

// stopPid: the tree of a re-adopted turn. taskkill /T kills the children
// (powershell, node, worker), like stopTree.
func stopPid(pid int) error {
	if pid <= 0 {
		return nil
	}
	tk := "taskkill.exe"
	if r := os.Getenv("SystemRoot"); r != "" {
		tk = filepath.Join(r, "System32", "taskkill.exe")
	}
	k := exec.Command(tk, "/PID", strconv.Itoa(pid), "/T", "/F")
	hideWindow(k)
	return k.Run()
}

func stopTree(c *exec.Cmd, done <-chan struct{}) error {
	tk := "taskkill.exe"
	if r := os.Getenv("SystemRoot"); r != "" {
		tk = filepath.Join(r, "System32", "taskkill.exe")
	}
	k := exec.Command(tk, "/PID", strconv.Itoa(c.Process.Pid), "/T", "/F")
	hideWindow(k)
	err := k.Run()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
	}
	if err != nil {
		return err
	}
	return c.Process.Kill()
}

// activeTree: the turn's process has not exited. Its pid cannot have been
// reused: the exec handle holds it until Wait ends.
func activeTree(c *exec.Cmd) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(c.Process.Pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil {
		return true
	}
	return code == 259 // STILL_ACTIVE
}

// stopPID stops a readopted turn, of which only the pid is known.
func stopPID(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
