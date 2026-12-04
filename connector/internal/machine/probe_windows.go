//go:build windows

package machine

import "os"

// LockHeld follows `verrou_tenu`: non-blocking shared probe (LockFileEx on
// the lock byte), released at once.
func LockHeld(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return FileLockHeld(f)
}
