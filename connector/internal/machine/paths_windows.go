//go:build windows

package machine

// Windows paths: equivalents of paths_unix.go, based on `path/filepath`
// (which already knows `\` and drive letters) rather than on the POSIX
// version ported from Python. Repository discovery has its own normalized
// paths (WindowsPath, discovery_windows_pure.go).

import "path/filepath"

// RealPath: absolute path, links resolved (os.path.realpath).
func RealPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return filepath.Clean(abs)
}

// Base follows filepath.Base (os.path.basename, native Windows).
func Base(p string) string { return filepath.Base(p) }

// Dir follows filepath.Dir (os.path.dirname, native Windows).
func Dir(p string) string { return filepath.Dir(p) }
