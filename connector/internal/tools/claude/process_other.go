//go:build !linux && !windows

package claude

import (
	"os/exec"

	"agora/connector/internal/contract"
)

// Outside Linux: no detached resume turn (the failure is judged in piloter).

func startDetached([]string, string, []string, string, string) (int, error) {
	return 0, contract.NotSupported("detached resume of claude")
}

// exitJob, jobExitRefused: not applicable outside Windows.
func exitJob(*exec.Cmd, bool)   {}
func jobExitRefused(error) bool { return false }
