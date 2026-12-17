//go:build windows

package turnspine

// The process tree of a turn on Windows: `taskkill /T /F` on the turn's pid.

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

// Prepare: the turn runs without a console window.
func Prepare(c *exec.Cmd) { HideWindow(c) }

// HideWindow: no console window for the turn's process.
func HideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// ReapChild: no child to reap on Windows.
func ReapChild(int) error { return errors.New("no child to reap on Windows") }

// WaitWriters: no-op on Windows.
func WaitWriters(int) {}

// StopPid: taskkill /T /F on a pid.
func StopPid(pid int) error {
	if pid <= 0 {
		return nil
	}
	tk := "taskkill.exe"
	if r := os.Getenv("SystemRoot"); r != "" {
		tk = filepath.Join(r, "System32", "taskkill.exe")
	}
	k := exec.Command(tk, "/PID", strconv.Itoa(pid), "/T", "/F")
	HideWindow(k)
	return k.Run()
}

// StopTree: taskkill /T /F on the turn's process tree.
func StopTree(c *exec.Cmd, done <-chan struct{}) error {
	tk := "taskkill.exe"
	if r := os.Getenv("SystemRoot"); r != "" {
		tk = filepath.Join(r, "System32", "taskkill.exe")
	}
	k := exec.Command(tk, "/PID", strconv.Itoa(c.Process.Pid), "/T", "/F")
	HideWindow(k)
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

// ActiveTree: whether the turn's process is still running.
func ActiveTree(c *exec.Cmd) bool {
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
