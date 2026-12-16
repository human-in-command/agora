package claude

import (
	"os"
	"path/filepath"
)

// removeLaunchLeftovers deletes the brief files earlier versions wrote for
// instructions too long for the command line. The server now keeps those behind
// the API, so nothing is written any more; a failure is ignored.
func removeLaunchLeftovers(stateDir string) {
	if stateDir != "" {
		_ = os.RemoveAll(filepath.Join(stateDir, "launch-instructions"))
	}
}
