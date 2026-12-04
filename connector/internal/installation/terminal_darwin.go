//go:build darwin

package installation

import (
	"os"

	"golang.org/x/sys/unix"
)

// fileIsTerminal: TIOCGETA succeeds on a terminal only.
func fileIsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}
