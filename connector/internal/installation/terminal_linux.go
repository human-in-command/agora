//go:build linux

package installation

import (
	"os"

	"golang.org/x/sys/unix"
)

// fileIsTerminal: TCGETS succeeds on a terminal only.
func fileIsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
