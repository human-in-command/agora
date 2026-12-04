//go:build !windows

package gemini

// The process tree of an agy acp server outside Windows: its own process group,
// killed as a whole (the CLI and its worker), SIGTERM then SIGKILL.

import (
	"os/exec"
	"syscall"
	"time"
)

func prepareTree(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func hideWindow(*exec.Cmd) {}

// stopPid: the tree of a re-adopted engine, of which we only have the pid
// (head of its group).
func stopPid(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return syscall.Kill(pid, syscall.SIGKILL)
	}
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		if syscall.Kill(-pid, 0) != nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return nil
}

// stopRelayProcess: sends SIGTERM to the detached relay (which then cleanly
// cuts its engine's group), waits up to 4 s for its exit, then sends SIGKILL if it
// is still alive.
func stopRelayProcess(pid int, alive func() bool) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if !alive() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	if alive() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func stopTree(c *exec.Cmd, done <-chan struct{}) error {
	pid := c.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return c.Process.Kill()
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return nil
}
