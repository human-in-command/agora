//go:build !windows

package machine

// POSIX paths (literal `/`), ported as is from `agora_machine.py`
// (`posixpath`): repository discovery (discovery.go, also !windows) only
// knows this form of path. Windows has its own version, based on
// `path/filepath` (paths_windows.go) — correct, but not proven (no Windows
// machine when it was written).

import (
	"os"
	"path/filepath"
	"strings"
)

// RealPath follows Python's `os.path.realpath` (non strict): links resolved
// component by component, what does not exist kept as is, then made
// absolute. Never an error.
func RealPath(path string) string {
	p, _ := joinReal("", path, map[string]*string{})
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return filepath.Clean(p)
}

func joinReal(path, rest string, seenSet map[string]*string) (string, bool) {
	if strings.HasPrefix(rest, "/") {
		rest = rest[1:]
		path = "/"
	}
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			if path != "" {
				var last string
				path, last = splitParts(path)
				if last == ".." {
					path = joinPath(path, "..", "..")
				}
			} else {
				path = ".."
			}
			continue
		}
		fresh := joinPath(path, name)
		st, err := os.Lstat(fresh)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			path = fresh
			continue
		}
		if v, already := seenSet[fresh]; already {
			if v != nil {
				path = *v
				continue
			}
			return joinPath(fresh, rest), false
		}
		seenSet[fresh] = nil
		target, err := os.Readlink(fresh)
		if err != nil {
			path = fresh
			continue
		}
		var ok bool
		path, ok = joinReal(path, target, seenSet)
		if !ok {
			return joinPath(path, rest), false
		}
		c := path
		seenSet[fresh] = &c
	}
	return path, true
}

// joinPath follows `posixpath.join` (an absolute component starts over from
// itself).
func joinPath(a string, parts ...string) string {
	out := a
	for _, p := range parts {
		switch {
		case strings.HasPrefix(p, "/"):
			out = p
		case out == "" || strings.HasSuffix(out, "/"):
			out += p
		default:
			out += "/" + p
		}
	}
	return out
}

// splitParts follows `posixpath.split`.
func splitParts(p string) (string, string) {
	i := strings.LastIndexByte(p, '/') + 1
	head, queue := p[:i], p[i:]
	if head != "" && strings.Trim(head, "/") != "" {
		head = strings.TrimRight(head, "/")
	}
	return head, queue
}

// Base follows `os.path.basename` (nothing after a final /).
func Base(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

// Dir follows `os.path.dirname`.
func Dir(p string) string { t, _ := splitParts(p); return t }
