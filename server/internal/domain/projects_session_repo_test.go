package domain

import "testing"

func TestSessionRepoNameAndIsolationAcrossSameToolSessions(t *testing.T) {
	if got := SessionRepoName("/home/alice/projects/agora/", "tactique"); got != "agora" {
		t.Fatalf("SessionRepoName(agora) = %q, want agora", got)
	}
	if got := SessionRepoName(`C:\Users\dev\repos\assistant\`, "tactique"); got != "assistant" {
		t.Fatalf("SessionRepoName(windows) = %q, want assistant", got)
	}
	if got := SessionRepoName("", "fallback-repo"); got != "fallback-repo" {
		t.Fatalf("SessionRepoName(empty) = %q, want fallback-repo", got)
	}

	// Two sessions of the same tool (e.g. gemini@sentinel) in different projects:
	// shared agentRepo was overwritten to "tactique", but session CWDs are authoritative.
	agoraPaths := []string{"/home/alice/projects/agora"}
	tactiquePaths := []string{"/home/alice/projects/tactique"}

	if !AgentMatchesRepository("tactique", []string{"/home/alice/projects/agora"}, "agora", agoraPaths) {
		t.Fatal("session in agora CWD must match agora repository")
	}
	if AgentMatchesRepository("tactique", []string{"/home/alice/projects/agora"}, "tactique", tactiquePaths) {
		t.Fatal("session in agora CWD must NOT match tactique just because shared agentRepo is tactique")
	}
	if !AgentMatchesRepository("tactique", nil, "tactique", tactiquePaths) {
		t.Fatal("when no session CWD exists, fallback to agentRepo must still match")
	}

	// When a repository has declared presence paths, AgentMatchesRepository must refuse a
	// different folder with the same basename (e.g. /tmp/agora), because AgentMatchesRepository
	// gates sheet write/verify permissions in sessionMatchesRepo.
	if AgentMatchesRepository("agora", []string{"/tmp/agora"}, "agora", agoraPaths) {
		t.Fatal("session in /tmp/agora must NOT match agora when presence paths are declared")
	}
	// Without declared presences, CWD basename still matches (while shared agentRepo stays ignored).
	if !AgentMatchesRepository("tactique", []string{"/home/alice/projects/assistant"}, "perso/assistant", nil) {
		t.Fatal("session in assistant CWD must match perso/assistant when no presence paths are declared")
	}
	if AgentMatchesRepository("assistant", []string{"/home/alice/projects/agora"}, "perso/assistant", nil) {
		t.Fatal("session in agora CWD must NOT match perso/assistant via shared agentRepo")
	}
}
