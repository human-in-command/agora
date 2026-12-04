// Comparison of Claude Code versions ("2.1.286").
package claude

import (
	"regexp"
	"strconv"
	"strings"
)

type chunk struct {
	kind int
	n    int64
	s    string
}

// versionKey follows `version_cle`.
func versionKey(v string) []chunk {
	var out []chunk
	for _, p := range regexp.MustCompile(`[._+~-]`).Split(strings.TrimSpace(v), -1) {
		if p == "" {
			continue
		}
		if n, err := strconv.ParseInt(p, 10, 64); err == nil && isDigits(p) {
			out = append(out, chunk{0, n, ""})
		} else {
			out = append(out, chunk{1, 0, p})
		}
	}
	return out
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// VersionBelow: version_cle(a) < version_cle(b).
func VersionBelow(a, b string) bool {
	x, y := versionKey(a), versionKey(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			if x[i].kind != y[i].kind {
				return x[i].kind < y[i].kind
			}
			if x[i].n != y[i].n {
				return x[i].n < y[i].n
			}
			return x[i].s < y[i].s
		}
	}
	return len(x) < len(y)
}
