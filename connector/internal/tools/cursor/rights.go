package cursor

// The cursor-agent CLI rewrites `~/.cursor/cli-config.json` on each turn, with
// the process umask (002 on the Linux server: the file goes to 0664). It carries
// the token (`authInfo`). The connector tightens the permissions, on Linux and
// macOS only, without ever reading the content: at spawn, and at the end of each
// turn it started (first turn and resumes). A failed chmod stays a log line: the
// turn goes on. No global umask: it would affect every file written by the
// connector.

import (
	"os"
	"path/filepath"
)

// cliConfigName: the token file. Its content is never opened.
const cliConfigName = "cli-config.json"

// wantedRights: the ceiling of `chemin` seen with `mode`. `cli-config.json`
// does not exceed 0600, a directory not 0700. Permissions already within the
// ceiling are returned as they are: nothing to set. Another file is not concerned.
func wantedRights(path string, mode os.FileMode) os.FileMode {
	perm := mode.Perm()
	var ceiling os.FileMode
	switch {
	case filepath.Base(path) == cliConfigName:
		ceiling = 0o600
	case mode.IsDir():
		ceiling = 0o700
	default:
		return perm
	}
	if perm&^ceiling != 0 {
		return ceiling
	}
	return perm
}

// tightenCursor: applies wantedRights to `~/.cursor` and, if it exists, to
// `cli-config.json`. Windows: nothing (profile ACL, out of scope).
func (a *Agent) tightenCursor() {
	if a.goos != "linux" && a.goos != "darwin" {
		return
	}
	if a.cursorFolder == "" {
		return
	}
	a.tightenPath(a.cursorFolder)
	a.tightenPath(filepath.Join(a.cursorFolder, cliConfigName))
}

// tightenPath: Stat, then Chmod if the permissions exceed the ceiling. The
// file is not opened. Missing: nothing. Failure: one line, the turn is not
// interrupted.
func (a *Agent) tightenPath(path string) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		a.journal("permissions on %s not checked (%v)", path, err)
		return
	}
	before := info.Mode().Perm()
	wanted := wantedRights(path, info.Mode())
	if wanted == before {
		return
	}
	if err := os.Chmod(path, wanted); err != nil {
		a.journal("permissions on %s not tightened (%04o → %04o): %v", path, before, wanted, err)
		return
	}
	a.journal("permissions on %s tightened (%04o → %04o)", path, before, wanted)
}
