//go:build !windows

package main

import (
	"os"
	"syscall"
)

// restartOn: replaces the process with the given binary (same PID: systemd
// and launchd see nothing), with the same arguments.
func restartOn(binary string) error {
	args := append([]string{binary}, os.Args[1:]...)
	return syscall.Exec(binary, args, os.Environ())
}
