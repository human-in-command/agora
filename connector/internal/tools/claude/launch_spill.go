// Oversized launch instructions: the CLI takes the instruction as its last
// argument, and an argument over MAX_ARG_STRLEN (128 KiB on Linux, 32 KiB
// UTF-16 on Windows) makes execve fail with E2BIG. Such an instruction is
// spilled to a private file the session reads first.
package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"agora/connector/internal/machine"
)

// launchSpillSeq makes spilled file names unique within a process.
var launchSpillSeq atomic.Int64

// spillLaunchInstruction writes an oversized instruction to a private 0600
// file under the connector's state directory, purging spills older than 24 h
// (best effort), and returns the spill directory and file path.
func (c *Claude) spillLaunchInstruction(instruction string) (string, string, error) {
	base := c.stateDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "odea-claude-launch-instructions")
	}
	dir := filepath.Join(base, "launch-instructions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	purgeOldLaunchSpills(dir, time.Now().Add(-24*time.Hour))
	path := filepath.Join(dir, fmt.Sprintf("launch-%d-%d.md", time.Now().UnixNano(), launchSpillSeq.Add(1)))
	if err := machine.WriteAtomic(path, []byte(instruction), 0o600); err != nil {
		return "", "", err
	}
	return dir, path, nil
}

// purgeOldLaunchSpills removes the spill files older than the cutoff; a failure
// never blocks a launch.
func purgeOldLaunchSpills(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// launchSpillPrompt is the short CLI prompt that points the session at its
// spilled brief.
func launchSpillPrompt(path string) string {
	return "Your full launch brief is in the file " + path +
		". Read that file entirely first, before any other action, and follow all of its instructions as your initial brief."
}
