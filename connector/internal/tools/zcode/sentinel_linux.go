//go:build linux

package zcode

import (
	"os/exec"
	"syscall"
)

// newGroup: the engine opens its own session (Setsid) — its pgid IS its pid,
// and it and its children (MCP, node_repl) stop together.
func newGroup(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// killGroupOf: SIGKILL to the engine's whole group.
func killGroupOf(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }

// startRelay: the relay in its own session; it is the systemd scope
// (offService) that takes it out of the service group.
func startRelay(build func() *exec.Cmd) (*exec.Cmd, error) {
	c := build()
	newGroup(c)
	return c, c.Start()
}
