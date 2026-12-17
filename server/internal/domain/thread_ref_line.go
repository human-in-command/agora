package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// ThreadRefLineMax bounds a line that names a thread, as BreadcrumbLineMax
// bounds a breadcrumb.
const ThreadRefLineMax = 200

// ThreadRefLine composes `<before>"<subject>" (thread #<id>)<after>` and
// shortens the subject, never the line: the quotes and the code always
// survive, so the reader keeps both the name of the thing and where to open
// it. The code stays whole — `thread #42` — so the web interface still turns
// it into a link.
func ThreadRefLine(before, subject string, threadID int64, after string) string {
	head := before + `"`
	tail := fmt.Sprintf(`" (thread #%d)%s`, threadID, after)
	room := ThreadRefLineMax - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail)
	clean := strings.Join(strings.Fields(subject), " ")
	switch {
	case room <= 0:
		clean = ""
	case utf8.RuneCountInString(clean) > room:
		runes := []rune(clean)
		if room > 1 {
			clean = string(runes[:room-1]) + subjectEllipsis
		} else {
			clean = subjectEllipsis
		}
	}
	return head + clean + tail
}
