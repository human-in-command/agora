//go:build !windows

package opencode

import "syscall"

// stopPID kills the group of a readopted turn, of which only the pid is known.
// No SIGTERM: a turn that wrote nothing has nothing to save, and a late write
// must not overwrite the stop event appended to its output. Adapter-only
// (the silence watcher's stop of a readopted turn); the in-memory turns go
// through the shared spine's Stop.
func stopPID(pid int) {
	if syscall.Kill(-pid, syscall.SIGKILL) != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
