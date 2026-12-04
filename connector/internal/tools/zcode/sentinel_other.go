//go:build !linux && !windows

package zcode

import "os/exec"

// Outside Linux and Windows, holding is not ported: these two actions only serve to
// compile; the engine process itself is killed by Close (Process.Kill).

func newGroup(*exec.Cmd) {}

func killGroupOf(int) {}

// startRelay: never called here (setEngineRelay stops before).
func startRelay(build func() *exec.Cmd) (*exec.Cmd, error) {
	c := build()
	return c, c.Start()
}
