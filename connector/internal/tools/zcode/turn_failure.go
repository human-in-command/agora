package zcode

import (
	"strings"
)

// turnAlreadyRunning: the engine refuses a prompt because a turn of this session is
// still running ("A prompt is already running for this session", seen on
// session/send). Judged on the text, like noResumeWords — before any `retryable`,
// since this refusal is a wait whatever it says.
func turnAlreadyRunning(why error) bool {
	return why != nil &&
		strings.Contains(strings.ToLower(why.Error()), "prompt is already running")
}
