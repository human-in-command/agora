package app

import (
	"testing"
	"time"

	"agora/server/internal/domain"
)

func TestParseLevelHelperAliasAndModelRankReserved(t *testing.T) {
	rank, ref := domain.ParseLevel("helper")
	if ref != nil || rank != domain.SmallHandsRank {
		t.Fatalf("ParseLevel(helper) = (%d, %v), want (%d, nil)", rank, ref, domain.SmallHandsRank)
	}

	if got := domain.ModelRank("claude-code", "claude-fable-5-2"); got != domain.ReservedRank {
		t.Fatalf("ModelRank(claude-fable-5-2) = %d, want %d", got, domain.ReservedRank)
	}
	if got := domain.ModelRank("", "claude-fable-5-2-20261001"); got != domain.ReservedRank {
		t.Fatalf("ModelRank(claude-fable-5-2-20261001) = %d, want %d", got, domain.ReservedRank)
	}

	agentActor := domain.Actor{Kind: domain.ActorSession, UserID: 1, SessionID: 10}
	if ref := domain.CheckLevelPermission(agentActor, domain.ModelRank("claude-code", "claude-fable-5-2")); ref != nil {
		t.Fatalf("expected agent to be allowed claude-fable-5-2, got %v", ref)
	}
}

func TestNormalizeReconnectKnownFrenchAliases(t *testing.T) {
	cases := map[string]string{
		"rc_1:demande": "rc_1:request",
		"rc_1:lien":    "rc_1:link",
		"rc_1:fait":    "rc_1:done",
		"rc_1:echoue":  "rc_1:failed",
		"rc_1:annule":  "rc_1:cancelled",
		"rc_1:expire":  "rc_1:expired",
		"rc_1:request": "rc_1:request",
		"":             "",
	}
	for in, want := range cases {
		if got := normalizeReconnectKnown(in); got != want {
			t.Errorf("normalizeReconnectKnown(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildQuotaAccountsMapPreservesScopedSaturation(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	wall := 100.0
	low := 20.0

	accountsByProv := map[string]domain.ToolAccount{
		"google":    {ID: 1, Provider: "google"},
		"anthropic": {ID: 2, Provider: "anthropic"},
	}
	quotasByProv := map[string][]domain.QuotaWindow{
		"google": {
			{ToolAccountID: 1, Scope: "", WindowName: "5h", Utilization: &low, ResetsAt: &reset, MeasuredAt: now},
			{ToolAccountID: 1, Scope: "gemini", WindowName: "5h", Utilization: &wall, ResetsAt: &reset, MeasuredAt: now},
		},
		"anthropic": {
			{ToolAccountID: 2, Scope: "", WindowName: "5h", Utilization: &low, ResetsAt: &reset, MeasuredAt: now},
		},
	}

	qaMap := buildQuotaAccountsMap(accountsByProv, quotasByProv, map[string]int{}, map[string]int{}, now)
	googleQA := qaMap["google"]
	if !googleQA.IsSaturatedFor(domain.ScopesForModel("gemini", "gemini-4-neon", "google")) {
		t.Fatal("expected google/gemini scope to be saturated when scoped 5h window is at 100%")
	}

	arb := domain.NewDefaultArbiter()
	installations := []domain.Installation{
		{ID: 10, MachineID: 1, Tool: "gemini"},
		{ID: 11, MachineID: 1, Tool: "claude-code"},
	}
	inst, model := pickFailoverTarget(arb, qaMap, installations, 1, "zai", "zcode", "glm-5.3")
	if inst == nil || inst.Tool != "claude-code" || model == "" {
		t.Fatalf("expected failover to pick unsaturated claude-code instead of saturated gemini scope, got (%v, %q)", inst, model)
	}
}

func TestResolveLaunchRepositoryNestedAndConfirmedChoices(t *testing.T) {
	instID := int64(10)
	installations := []domain.Installation{
		{
			ID:           instID,
			MachineID:    2,
			Tool:         "gemini",
			Capabilities: []byte(`{"repositories":[{"name":"forge-local","path":"/home/dev/projects/infra/forge-local","source":"session"},{"name":"Source_Matrix","path":"/home/dev/projects/pro/source_matrix","source":"session"}]}`),
		},
	}
	choices := []domain.InventoryChoice{
		{MachineID: 2, Kind: "repository", Key: "/home/dev/projects/infra/forge-local", State: "confirmed"},
		{MachineID: 2, Kind: "repository", Key: "/home/dev/projects/infra/unlisted-repo", State: "confirmed"},
		{MachineID: 2, Kind: "repository", Key: "/home/dev/projects/infra/excluded-repo", State: "excluded"},
	}

	// Exact declared name.
	if repo, cwd := resolveLaunchRepository("forge-local", installations, &instID, choices); repo != "forge-local" || cwd != "" {
		t.Fatalf("exact name: got (%q, %q), want (forge-local, \"\")", repo, cwd)
	}
	// Case and dash/underscore tolerance.
	if repo, cwd := resolveLaunchRepository("source-matrix", installations, &instID, choices); repo != "Source_Matrix" || cwd != "" {
		t.Fatalf("normalized name: got (%q, %q), want (Source_Matrix, \"\")", repo, cwd)
	}
	// Nested relative suffix matching a declared repository path.
	if repo, cwd := resolveLaunchRepository("infra/forge-local", installations, &instID, choices); repo != "forge-local" || cwd != "" {
		t.Fatalf("nested suffix declared: got (%q, %q), want (forge-local, \"\")", repo, cwd)
	}
	// Full path matching a declared repository.
	if repo, cwd := resolveLaunchRepository("/home/dev/projects/infra/forge-local", installations, &instID, choices); repo != "forge-local" || cwd != "" {
		t.Fatalf("full path declared: got (%q, %q), want (forge-local, \"\")", repo, cwd)
	}
	// Nested suffix matching a confirmed inventory_choice not yet declared by connector.
	if repo, cwd := resolveLaunchRepository("infra/unlisted-repo", installations, &instID, choices); repo != "" || cwd != "/home/dev/projects/infra/unlisted-repo" {
		t.Fatalf("nested suffix confirmed choice: got (%q, %q), want (\"\", /home/dev/projects/infra/unlisted-repo)", repo, cwd)
	}
	// Excluded inventory_choice is NOT resolved to folder.
	if repo, cwd := resolveLaunchRepository("infra/excluded-repo", installations, &instID, choices); repo != "infra/excluded-repo" || cwd != "" {
		t.Fatalf("excluded choice: got (%q, %q), want (infra/excluded-repo, \"\")", repo, cwd)
	}
}

func TestMergeConfirmedRepositoryFolders(t *testing.T) {
	sessionFolders := []string{"/home/dev/projects/app-a", "/home/dev/projects/infra/forge-local"}
	choices := []domain.InventoryChoice{
		{Kind: "repository", Key: "/home/dev/projects/infra/forge-local", State: "confirmed"},
		{Kind: "repository", Key: "/home/dev/projects/infra/new-repo", State: "confirmed"},
		{Kind: "repository", Key: "/home/dev/projects/infra/ignored", State: "excluded"},
		{Kind: "root", Key: "/home/dev", State: "confirmed"},
	}
	got := mergeConfirmedRepositoryFolders(sessionFolders, choices)
	want := []string{
		"/home/dev/projects/app-a",
		"/home/dev/projects/infra/forge-local",
		"/home/dev/projects/infra/new-repo",
	}
	if len(got) != len(want) {
		t.Fatalf("mergeConfirmedRepositoryFolders len = %d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mergeConfirmedRepositoryFolders[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNormalizeToolAliasAndSpawnFailureFormatting(t *testing.T) {
	aliasCases := map[string]string{
		"claude":       "claude-code",
		"CLAUDE":       "claude-code",
		"claude_code":  "claude-code",
		"cursor":       "cursor-agent",
		"gemini-cli":   "gemini",
		"codex-cli":    "codex",
		"claude-code":  "claude-code",
		"custom-tool":  "custom-tool",
		"  ":           "",
	}
	for in, want := range aliasCases {
		if got := domain.NormalizeToolAlias(in); got != want {
			t.Errorf("NormalizeToolAlias(%q) = %q, want %q", in, got, want)
		}
	}

	if got := domain.ProviderOfTool("claude"); got != "anthropic" {
		t.Errorf("ProviderOfTool(claude) = %q, want anthropic", got)
	}
	if got := domain.ProviderOfTool("gemini-cli"); got != "google" {
		t.Errorf("ProviderOfTool(gemini-cli) = %q, want google", got)
	}

	reason := extractActionFailureReason(
		ActionResultInput{Detail: "tool not installed", Error: "exit 1"},
		map[string]any{"detail": "tool not installed", "error": "exit 1"},
	)
	if reason != "tool not installed (exit 1)" {
		t.Fatalf("extractActionFailureReason = %q, want %q", reason, "tool not installed (exit 1)")
	}

	act := domain.Action{
		ID:         42,
		State:      domain.ActionStateFailed,
		Parameters: []byte(`{"tool":"claude-code","machine":"worker-host","role":"reviewer"}`),
	}
	content, evData := formatSpawnFailureMessage(act, "binary missing")
	wantContent := "Session launch failed (action #42, claude-code on worker-host, role: reviewer): binary missing"
	if content != wantContent {
		t.Fatalf("formatSpawnFailureMessage content = %q, want %q", content, wantContent)
	}
	if len(evData) == 0 {
		t.Fatal("expected non-empty event_data JSON")
	}
}
