//go:build !windows

package cursor

// Outside Windows (the Linux server first) — the CLI resolved through its
// launcher `~/.local/bin/cursor-agent` (link to versions/<v>), and the tree of a
// turn killed through its process group.

import (
	"agora/connector/internal/tools/turnspine"
	"strings"
	"testing"
)

func TestLeaderState(t *testing.T) {
	z := "1238442 (sh) Z 1 1238442 1 0 -1 0 0 0 0 0 0 0 0 20 0 1 0 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0"
	if turnspine.LeaderState(z) != "Z" {
		t.Fatalf("zombie : %q", turnspine.LeaderState(z))
	}
	s := strings.Replace(z, ") Z ", ") S ", 1)
	if turnspine.LeaderState(s) != "S" {
		t.Fatalf("vivant : %q", turnspine.LeaderState(s))
	}
	if turnspine.LeaderState("pas une ligne") != "" {
		t.Fatal("illisible")
	}
}
