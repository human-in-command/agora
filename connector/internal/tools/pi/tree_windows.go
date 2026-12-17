//go:build windows

package pi

// The process tree of a turn on Windows: `taskkill /T /F` on the turn's pid.
// The CLI is an npm batch launcher (`pi.cmd`): it must never go through
// cmd.exe (the command line of a .cmd is re-parsed), so the turn's arguments
// travel in environment variables and the call goes through the `.ps1` npm
// ships beside the `.cmd` (the cursor-agent pattern).

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func prepareTree(c *exec.Cmd) { hideWindow(c) }

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// wrapCommand: on Windows, a `.cmd` bin is called through powershell with the
// arguments in ODEA_PI_A<n> environment variables.
func wrapCommand(argv []string, env *[]string) []string {
	if len(argv) == 0 {
		return argv
	}
	bin := argv[0]
	ext := strings.ToLower(filepath.Ext(bin))
	if ext != ".cmd" && ext != ".bat" {
		return argv
	}
	ps1 := bin[:len(bin)-len(ext)] + ".ps1"
	call := []string{"&", "$env:ODEA_PI_PS1"}
	for n, a := range argv[1:] {
		k := fmt.Sprintf("ODEA_PI_A%d", n)
		*env = append(*env, k+"="+a)
		call = append(call, "$env:"+k)
	}
	*env = append(*env, "ODEA_PI_PS1="+ps1)
	return []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", strings.Join(call, " ") + "; exit $LASTEXITCODE"}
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
