package zcode

// The commands displayed at welcome and watch (`agora attendre …`), shell
// formatted, ported from `delivery`: nothing but ZCode used them (the idle watch
// command and its restart are specific to this tool).

import (
	"regexp"
	"strings"
)

var unsafeRe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// quote follows `shlex.quote`.
func quote(s string) string {
	if s == "" {
		return "''"
	}
	if !unsafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// joinPath follows `shlex.join`.
func joinPath(words []string) string {
	q := make([]string, len(words))
	for i, m := range words {
		q[i] = quote(m)
	}
	return strings.Join(q, " ")
}
