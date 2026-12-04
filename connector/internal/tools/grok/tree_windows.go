//go:build windows

package grok

// Process tree isolation on Windows: hidden console window and `taskkill /T /F`
// to terminate the CLI and any spawned child process together.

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

func reapChild(int) error { return errors.New("no child to reap on Windows") }

func waitWriters(int) {}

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
