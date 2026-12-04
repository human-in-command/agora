package machine

import (
	"testing"
)

func TestListedWorktrees(t *testing.T) {
	output := "worktree /a/depot\nHEAD 1234\nbranch refs/heads/main\n\nworktree /a/depot/.claude/worktrees/t1\nHEAD 5678\n" +
		"branch refs/heads/lot\n\nworktree C:/Users/x/w\r\nHEAD 9\r\n"
	got := listedWorktrees(output)
	if len(got) != 3 || got[0] != "/a/depot" || got[1] != "/a/depot/.claude/worktrees/t1" || got[2] != "C:/Users/x/w" {
		t.Fatalf("%q", got)
	}
}
