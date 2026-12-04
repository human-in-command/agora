//go:build windows

package zcode

// Holding on Windows: the engine (the ZCode.exe app in Node mode) starts without a
// window; its TREE — the engine and its children (MCP, node_repl) — stops through
// `taskkill /T /F`, like cursor's turns (tree_windows.go): TerminateProcess does
// not kill children.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// newGroup: no process group on Windows — the engine starts without a window
// (HideWindow, CREATE_NO_WINDOW: nothing flashes on screen), its tree stops through
// killGroupOf.
func newGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// killGroupOf: the engine tree (engine + MCP + node_repl) through taskkill /T /f,
// idempotent.
func killGroupOf(pid int) {
	if pid <= 0 {
		return
	}
	tk := "taskkill.exe"
	if r := os.Getenv("SystemRoot"); r != "" {
		tk = filepath.Join(r, "System32", "taskkill.exe")
	}
	k := exec.Command(tk, "/PID", strconv.Itoa(pid), "/T", "/F")
	newGroup(k)
	_ = k.Run()
}

// startRelay: an engine relay starts without a console, in its own group, like
// machineWindows.LancerDetache: leaving the scheduled task's job is attempted
// (CREATE_BREAKAWAY_FROM_JOB), falling back into the job on refusal. On a tested
// Windows machine, the job refuses the exit (limits 0x0) — and the fallback is
// enough: `schtasks /End` does not terminate the task tree, the relay and its engine
// survive the restart (tested). Its engine, a windowless console child, starts
// without 0xc0000142 (same test).
func startRelay(build func() *exec.Cmd) (*exec.Cmd, error) {
	launch := func(flags uint32) (*exec.Cmd, error) {
		c := build()
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		return c, c.Start()
	}
	base := uint32(windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS)
	c, err := launch(base | windows.CREATE_BREAKAWAY_FROM_JOB)
	if err != nil && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		c, err = launch(base)
	}
	return c, err
}
