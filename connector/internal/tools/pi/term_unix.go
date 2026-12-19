//go:build !windows

package pi

import "syscall"

// terminatePid: SIGTERM — Pi's orderly shutdown (it finishes its pending work).
func terminatePid(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
