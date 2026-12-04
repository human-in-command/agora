// Package journal: the service log in `~/.agora/journal/agora.log` when no
// service manager keeps its error output (Windows: the scheduled task has no
// journald). Rotating, 5 files of 1 MB at most, at service start.
package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Bounds (5 × 1 MB).
const (
	MaxSize = 1 << 20
	Files   = 5
)

// Rotate: if `chemin` exceeds MaxSize, `agora.log.3` → `.4`, …,
// `agora.log` → `.1` (the oldest, `.Files-1`, is overwritten).
func Rotate(path string) error {
	st, err := os.Stat(path)
	if err != nil || st.Size() < MaxSize {
		return nil
	}
	for i := Files - 2; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", path, i)
		if _, err := os.Stat(src); err == nil {
			dst := fmt.Sprintf("%s.%d", path, i+1)
			_ = os.Remove(dst)
			if err := os.Rename(src, dst); err != nil {
				return err
			}
		}
	}
	dst := path + ".1"
	_ = os.Remove(dst)
	return os.Rename(path, dst)
}

// Open: the log (rotated if needed), opened for append, 0600.
func Open(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := Rotate(path); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
}

// Append: a timestamped line (`<date> <origin>: <message>`) at the end of
// the log, from a process other than the service (the hook shim). Rotation
// is attempted but not required: on Windows, the service keeps the file open
// and the rename fails; the line is appended anyway.
func Append(path, origin, message string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	_ = Rotate(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	message = strings.Join(strings.Fields(message), " ") // a single line
	_, err = fmt.Fprintf(f, "%s %s: %s\n", time.Now().Format("2006-01-02T15:04:05"), origin, message)
	return err
}
