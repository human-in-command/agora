package domain

import (
	"bytes"
	"encoding/json"
	"strings"
)

// LaunchActionDeclaredSession extracts the session identifier that a launch
// action reported in its result, as text. It returns "" when the result
// carries none: the launch produced no session to relay to.
func LaunchActionDeclaredSession(actionResult []byte) string {
	trimmed := bytes.TrimSpace(actionResult)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var res map[string]any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		return ""
	}
	switch v := res["session_id"].(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	default:
		return ""
	}
}

// LaunchCompletedWithoutSession reports whether a finished launch action
// failed its handoff by never declaring a successor session: the relay has
// nothing left to wait for and must be abandoned at once, not on its
// deadline.
func LaunchCompletedWithoutSession(actionState string, actionResult []byte) bool {
	return actionState == ActionStateDone && LaunchActionDeclaredSession(actionResult) == ""
}
