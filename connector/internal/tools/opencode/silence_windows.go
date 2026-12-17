//go:build windows

package opencode

import "os"

// stopPID stops a readopted turn, of which only the pid is known. Adapter-only
// (the silence watcher's stop of a readopted turn).
func stopPID(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
