package machine

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Expand follows `os.path.expanduser` for `~` and `~/…` (the $HOME).
func Expand(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home := PersonalFolder()
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, filepath.FromSlash(p[2:]))
	}
	return strings.TrimRight(home, "/") + p[1:]
}

// PersonalFolder: $HOME, otherwise the user's folder. On Windows, always
// %USERPROFILE% (os.UserHomeDir): a HOME set by Git Bash or Cygwin is not
// that of Claude Code (os.homedir()) nor of Agora.
func PersonalFolder() string {
	if runtime.GOOS != "windows" {
		if h := os.Getenv("HOME"); h != "" {
			return h
		}
	}
	h, _ := os.UserHomeDir()
	return h
}

// Canonical: `realpath(expanduser(chemin))`.
func Canonical(path string) string { return RealPath(Expand(path)) }

// IsDir: os.path.isdir (links followed).
func IsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// IsRegularFile: os.path.isfile (links followed).
func IsRegularFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// PatternToRegexp follows `fnmatch.translate`: `*`, `?`, `[…]`, `[!…]`; the
// rest literal (no escaping by `\`, as in Python).
func PatternToRegexp(pattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`(?s)^`)
	r := []rune(pattern)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			j := i + 1
			if j < len(r) && r[j] == '!' {
				j++
			}
			if j < len(r) && r[j] == ']' {
				j++
			}
			for j < len(r) && r[j] != ']' {
				j++
			}
			if j >= len(r) {
				b.WriteString(`\[`)
				continue
			}
			body := string(r[i+1 : j])
			i = j
			neg := strings.HasPrefix(body, "!")
			if neg {
				body = body[1:]
			}
			var cl strings.Builder
			for _, x := range body {
				switch x {
				case '\\', ']', '[', '^':
					cl.WriteByte('\\')
				}
				cl.WriteRune(x)
			}
			if neg {
				b.WriteString("[^" + cl.String() + "]")
			} else if cl.Len() == 0 {
				b.WriteString("[^\\s\\S]")
			} else {
				b.WriteString("[" + cl.String() + "]")
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`$`)
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile(`^` + regexp.QuoteMeta(pattern) + `$`)
	}
	return re
}

// Fnmatch follows `fnmatch.fnmatchcase`.
func Fnmatch(name, pattern string) bool { return PatternToRegexp(pattern).MatchString(name) }
