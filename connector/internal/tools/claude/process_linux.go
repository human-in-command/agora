//go:build linux

package claude

// Starting a `claude --resume` resume turn, on Linux.

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// startDetached: the process in its own session (it survives a restart of the
// connector), standard output and errors in their files — the pattern of the
// ZCode turn (zcode/processus_linux.go).
func startDetached(cmd []string, folder string, env []string, output, errs string) (int, error) {
	if len(cmd) == 0 {
		return 0, errors.New("empty command")
	}
	so, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer so.Close()
	se, err := os.OpenFile(errs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer se.Close()
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Dir, c.Env, c.Stdout, c.Stderr = folder, env, so, se
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return 0, err
	}
	go func() { _ = c.Wait() }() // no zombie
	return c.Process.Pid, nil
}

// exitJob, jobExitRefused: not applicable on Linux (the control group
// is left through systemd-run: machine.OutsideService).
func exitJob(*exec.Cmd, bool)   {}
func jobExitRefused(error) bool { return false }

// isArgListTooLong: execve hit MAX_ARG_STRLEN (E2BIG).
func isArgListTooLong(err error) bool { return errors.Is(err, syscall.E2BIG) }
