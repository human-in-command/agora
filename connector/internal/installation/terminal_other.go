//go:build !linux && !darwin && !windows

package installation

import "os"

// fileIsTerminal: without a dedicated system call, the only clue is the
// "character device" mode.
func fileIsTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
