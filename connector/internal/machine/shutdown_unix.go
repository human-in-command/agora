//go:build unix

package machine

import (
	"errors"
	"syscall"
)

const shutdownSupported = true

// signalTarget: -pid (the group) if pid is its leader and it is not the
// connector's group; pid otherwise.
func signalTarget(pid int) int {
	g, err := syscall.Getpgid(pid)
	if err != nil || g != pid || g == syscall.Getpgrp() {
		return pid
	}
	return -pid
}

// signalProcess: SIGTERM (strong: SIGKILL); a process already gone is not an
// error.
func signalProcess(target int, strong bool) error {
	s := syscall.SIGTERM
	if strong {
		s = syscall.SIGKILL
	}
	if err := syscall.Kill(target, s); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
