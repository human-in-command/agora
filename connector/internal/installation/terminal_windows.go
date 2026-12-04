//go:build windows

package installation

import (
	"os"

	"golang.org/x/sys/windows"
)

// fileIsTerminal: GetConsoleMode succeeds on a console only (neither a
// pipe nor NUL).
func fileIsTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
