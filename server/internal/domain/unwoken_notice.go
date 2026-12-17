package domain

import (
	"fmt"
	"strings"
)

// unwokenNoticeMax is how many sleeping sessions a write notice names.
const unwokenNoticeMax = 3

// UnwokenNotice tells the agent who wrote a message which hibernated
// participants it did not wake, and how to reach them; "" when there is none.
func UnwokenNotice(asleep []SleepingSession) string {
	if len(asleep) == 0 {
		return ""
	}
	var names []string
	for _, s := range asleep {
		if len(names) == unwokenNoticeMax {
			break
		}
		name := s.AgentName
		if s.MachineName != "" {
			name += "@" + s.MachineName
		}
		if s.Code != "" {
			name += "#" + s.Code
		}
		names = append(names, name)
	}
	list := strings.Join(names, ", ")
	if rest := len(asleep) - len(names); rest > 0 {
		list += fmt.Sprintf(" and %d others", rest)
	}
	return "Asleep, not woken by this message: " + list +
		". Only if you need an answer from one: a request to it, a reply to one of its messages, or its exact mention."
}
