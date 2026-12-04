//go:build windows

package gemini

// The process tree on Windows: `taskkill /T /F` on the pid (kills the children).

import (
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

// stopPid: the tree of a re-adopted engine. taskkill /T kills the children,
// like stopTree.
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

func stopRelayProcess(pid int, _ func() bool) {
	_ = stopPid(pid)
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
