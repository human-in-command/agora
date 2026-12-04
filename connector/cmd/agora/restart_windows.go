//go:build windows

package main

import (
	"os"
	"os/exec"
)

// startOn: starts the given binary with the same arguments, and returns
// its pid (a running executable cannot be replaced on Windows: the caller
// then exits, checkedRestart).
func startOn(binary string) (int, error) {
	cmd := exec.Command(binary, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}
