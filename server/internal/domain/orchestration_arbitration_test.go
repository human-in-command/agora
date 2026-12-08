package domain_test

import (
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
)

func TestModelRankLongestExactMatch(t *testing.T) {
	cases := []struct {
		tool    string
		modelID string
		want    int
	}{
		{"gemini", "gemini-4-hydrogen", domain.SmallHandsRank},
		{"gemini", "gemini-4-hydrogen-low", domain.SmallHandsRank},
		{"gemini", "gemini-4-hydrogen-medium", domain.SmallHandsRank},
		{"gemini", "gemini-4-hydrogen-xhigh", domain.AgentRank},
		{"gemini", "gemini-4-neon", domain.AgentRank},
		{"gemini", "gemini-4-neon-medium", domain.AgentRank},
		{"gemini", "gemini-4-neon-high", domain.CoordinatorRank},
		{"gemini", "gemini-4-carbon-high", domain.CoordinatorRank},
		{"gemini", "gemini-4-neon-xhigh", domain.ExpertRank},
		{"gemini", "gemini-4-neon-high-20261201", domain.CoordinatorRank},
		{"gemini", "gemini-4-neon-xhigh-preview", domain.ExpertRank},
		{"", "google/gemini-4-neon-high", domain.CoordinatorRank},
		{"", "google/gemini-4-neon-xhigh", domain.ExpertRank},
		{"zcode", "glm-5.3-flash", domain.SmallHandsRank},
		{"zcode", "glm-5.3", domain.SmallHandsRank},
		{"zcode", "account:zai-individual-coding-plan/GLM-5.3", domain.SmallHandsRank},
		{"zcode", "account:zai-individual-coding-plan/GLM-5.3-Flash", domain.SmallHandsRank},
		{"zcode", "glm-5.3-high", domain.SmallHandsRank},
		{"codex", "gpt-6-luna", domain.SmallHandsRank},
		{"codex", "gpt-6.1-terra", domain.AgentRank},
		{"codex", "gpt-6.2-sol", domain.CoordinatorRank},
		{"codex", "gpt-6.2-astra", domain.ExpertRank},
		{"claude-code", "claude-haiku-5-5", domain.SmallHandsRank},
		{"claude-code", "claude-sonnet-5-5", domain.AgentRank},
		{"claude-code", "claude-opus-5-5", domain.CoordinatorRank},
		{"claude-code", "claude-fable-5-2", domain.ReservedRank},
		{"", "claude-fable-5-2-20261101", domain.ReservedRank},
		{"", "unknown-model-xyz", 0},
	}

	for _, tc := range cases {
		if got := domain.ModelRank(tc.tool, tc.modelID); got != tc.want {
			t.Errorf("ModelRank(%q, %q) = %d, want %d", tc.tool, tc.modelID, got, tc.want)
		}
	}
}

func TestNoticeTrail(t *testing.T) {
	warned := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	if !domain.NoticeTrail(nil, warned, domain.EndWithoutThreadActiveWindow) {
		t.Fatal("nil lastActivity must stay in notice trail")
	}
	within := warned.Add(3 * time.Minute)
	if !domain.NoticeTrail(&within, warned, domain.EndWithoutThreadActiveWindow) {
		t.Fatal("activity 3m after warning must stay in notice trail")
	}
	boundary := warned.Add(10 * time.Minute)
	if !domain.NoticeTrail(&boundary, warned, domain.EndWithoutThreadActiveWindow) {
		t.Fatal("activity at exact 10m boundary must stay in notice trail")
	}
	later := warned.Add(10*time.Minute + time.Second)
	if domain.NoticeTrail(&later, warned, domain.EndWithoutThreadActiveWindow) {
		t.Fatal("activity after 10m window must exit notice trail and reset grace")
	}
}

func TestFormatSpawnSessionNameAndInstruction(t *testing.T) {
	if got := domain.FormatSpawnSessionName("Lot 2D: Arbitration & Spawn!", 42); got != "agora-42-lot-2d-arbitration-spawn" {
		t.Fatalf("FormatSpawnSessionName = %q, want agora-42-lot-2d-arbitration-spawn", got)
	}
	if got := domain.FormatSpawnSessionName("   ", 7); got != "agora-7" {
		t.Fatalf("FormatSpawnSessionName(blank) = %q, want agora-7", got)
	}
	longName := domain.FormatSpawnSessionName("very-long-role-name-that-exceeds-thirty-characters-easily", 9)
	if !strings.HasPrefix(longName, "agora-9-") || len(strings.TrimPrefix(longName, "agora-9-")) > 30 {
		t.Fatalf("FormatSpawnSessionName(long) = %q, slug exceeds 30 chars", longName)
	}

	instr := domain.FormatSpawnInstruction(123, "Release prep", "coord@host", "Run the verification suite.", 456)
	want := "Brief from coord@host, thread 123 \"Release prep\" (msg 456):\n\nRun the verification suite."
	if instr != want {
		t.Fatalf("FormatSpawnInstruction = %q, want %q", instr, want)
	}

	noBrief := domain.FormatSpawnInstruction(123, "Release prep", "coord@host", "", 0)
	if !strings.Contains(noBrief, "without a brief") || !strings.Contains(noBrief, "agora read 123") {
		t.Fatalf("FormatSpawnInstruction(noBrief) = %q", noBrief)
	}

	dashBrief := domain.FormatSpawnInstruction(0, "", "coord@host", "--flag-like brief", 0)
	if strings.HasPrefix(dashBrief, "-") || !strings.Contains(dashBrief, "--flag-like brief") {
		t.Fatalf("FormatSpawnInstruction(dashBrief) = %q", dashBrief)
	}
}

func TestRepositoryApproval(t *testing.T) {
	if !domain.ToolRequiresRepoApproval("claude-code") || !domain.ToolRequiresRepoApproval("cursor-agent") {
		t.Fatal("expected claude-code and cursor-agent to require repository approval")
	}
	if domain.ToolRequiresRepoApproval("gemini") || domain.ToolRequiresRepoApproval("zcode") {
		t.Fatal("expected gemini and zcode not to require repository approval")
	}

	choices := []domain.InventoryChoice{
		{Kind: "root", Key: "/srv/projects", State: "confirmed"},
		{Kind: "trusted_root", Key: "/srv/projects", State: "confirmed"},
		{Kind: "repository", Key: "/srv/projects/excluded-repo", State: "excluded"},
		{Kind: "repository", Key: "/opt/manual-repo", State: "confirmed"},
	}

	if ok, root := domain.CheckRepositoryApproval("/srv/projects/new-repo", choices); !ok || root != "/srv/projects" {
		t.Fatalf("expected descendant of trusted root to be approved, got ok=%v root=%q", ok, root)
	}
	if ok, _ := domain.CheckRepositoryApproval("/srv/projects/excluded-repo", choices); ok {
		t.Fatal("explicitly excluded repository must override trusted root")
	}
	if ok, _ := domain.CheckRepositoryApproval("/opt/manual-repo", choices); !ok {
		t.Fatal("explicitly confirmed repository must be approved")
	}
	if ok, _ := domain.CheckRepositoryApproval("/srv/projects2/other", choices); ok {
		t.Fatal("sibling directory sharing string prefix must not be approved")
	}
	if ok, _ := domain.CheckRepositoryApproval("/tmp/unapproved", choices); ok {
		t.Fatal("unapproved repository must be rejected")
	}
}
