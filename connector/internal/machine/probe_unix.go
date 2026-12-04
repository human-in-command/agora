//go:build unix

package machine

import (
	"errors"
	"os"
	"syscall"
)

// LockHeld follows `verrou_tenu`: non-blocking shared probe, released at
// once (a living relay or watch holds it).
func LockHeld(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}
