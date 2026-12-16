//go:build !linux && !windows

package claude

import (
	"errors"
	"os/exec"
	"syscall"

	"agora/connector/internal/contract"
)

// Outside Linux: no detached resume turn (the failure is judged in piloter).

func startDetached([]string, string, []string, string, string) (int, error) {
	return 0, contract.NotSupported("detached resume of claude")
}

// exitJob, jobExitRefused: not applicable outside Windows.
func exitJob(*exec.Cmd, bool)   {}
func jobExitRefused(error) bool { return false }

// isArgListTooLong: execve hit the OS argument limit (E2BIG).
func isArgListTooLong(err error) bool { return errors.Is(err, syscall.E2BIG) }
