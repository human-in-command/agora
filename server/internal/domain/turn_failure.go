package domain

import "strings"

const turnFailureCauseMax = 200

// TurnFailureCause cleans the cause a connector gives for a failed turn: one
// bounded line.
func TurnFailureCause(raw string) string {
	s := strings.TrimRight(strings.Join(strings.Fields(raw), " "), ". ")
	if s == "" {
		return "unknown error"
	}
	if r := []rune(s); len(r) > turnFailureCauseMax {
		s = strings.TrimSpace(string(r[:turnFailureCauseMax-1])) + "…"
	}
	return s
}

// TurnFailureLine is the cause followed by what to do, when Agora knows it.
func TurnFailureLine(cause, tool, machine string, signIn bool) string {
	if !signIn {
		return cause + "."
	}
	if tool == "" {
		tool = "the tool"
	}
	if machine != "" {
		machine = " on " + machine
	}
	return cause + ". Sign in to " + tool + machine + " again."
}
