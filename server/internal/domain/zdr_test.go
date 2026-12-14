package domain

import (
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestZDRProviderAndToolGuarantees(t *testing.T) {
	for _, provider := range []string{"anthropic", "google", "zai", "cursor", "local"} {
		if !ProviderGuaranteesZDR(provider) {
			t.Errorf("expected provider %q to guarantee ZDR", provider)
		}
	}
	for _, provider := range []string{"opencode", "", "unknown-new-provider", "openrouter", "mistral", "xai", "openai"} {
		if ProviderGuaranteesZDR(provider) {
			t.Errorf("expected provider %q NOT to guarantee ZDR", provider)
		}
	}
	for _, tool := range []string{"claude-code", "gemini", "zcode", "cursor-agent"} {
		if !ToolGuaranteesZDR(tool) {
			t.Fatalf("expected %q to guarantee ZDR", tool)
		}
	}
	for _, tool := range []string{"opencode", "vibe", "grok", "codex", "codex-cli", "open-code", "unknown-tool"} {
		if ToolGuaranteesZDR(tool) {
			t.Fatalf("expected %q NOT to guarantee ZDR", tool)
		}
	}
}

func TestCanonicalRepoPathKeyAndUnderRoot(t *testing.T) {
	if got := CanonicalRepoPathKey("/home/dev/proj/"); got != "/home/dev/proj" {
		t.Fatalf("CanonicalRepoPathKey trailing slash = %q, want /home/dev/proj", got)
	}
	if got := CanonicalRepoPathKey("/"); got != "" {
		t.Fatalf("CanonicalRepoPathKey root = %q, want empty", got)
	}
	if got := CanonicalRepoPathKey("relative/path"); got != "" {
		t.Fatalf("CanonicalRepoPathKey relative = %q, want empty", got)
	}
	if got := CanonicalRepoPathKey("/home/dev/../etc"); got != "" {
		t.Fatalf("CanonicalRepoPathKey dotdot = %q, want empty", got)
	}
	if got := CanonicalRepoPathKey(`C:\Users\Dev\Repo\`); got != `c:\users\dev\repo` {
		t.Fatalf("CanonicalRepoPathKey windows = %q, want c:\\users\\dev\\repo", got)
	}
	if !UnderRootPath("/home/a/sub", "/home/a") {
		t.Fatal("expected /home/a/sub under /home/a")
	}
	if UnderRootPath("/home/ab", "/home/a") {
		t.Fatal("expected /home/ab NOT under /home/a")
	}
	if UnderRootPath(`C:\Work\App`, "/home/a") {
		t.Fatal("windows path must not match POSIX root")
	}
}

func TestLaunchAndSessionRequiresZDR(t *testing.T) {
	insts := []Installation{
		{
			ID:        1,
			MachineID: 10,
			Tool:      "codex",
			Capabilities: []byte(`{"repositories":[
				{"name":"public-oss","path":"/home/dev/public-oss"},
				{"name":"private-app","path":"/home/dev/private-app"}
			]}`),
		},
	}
	choices := []InventoryChoice{
		{MachineID: 10, Kind: "repository_zdr", Key: "/home/dev/public-oss", State: "excluded"},
		{MachineID: 10, Kind: "repository_zdr", Key: "/home/dev/private-app", State: "confirmed"},
	}

	// Safe by default: unknown repo or folder outside declared repo requires ZDR.
	if !LaunchRequiresZDR("", "", insts, choices) {
		t.Fatal("empty target must require ZDR")
	}
	if !LaunchRequiresZDR("unknown-repo", "", insts, choices) {
		t.Fatal("unknown repo must require ZDR")
	}
	if !LaunchRequiresZDR("", "/home/dev/outside", insts, choices) {
		t.Fatal("folder outside declared repos must require ZDR")
	}

	// Explicitly excluded repo allows non-ZDR tools.
	if LaunchRequiresZDR("public-oss", "", insts, choices) {
		t.Fatal("public-oss excluded from ZDR should not require ZDR")
	}
	if LaunchRequiresZDR("", "/home/dev/public-oss/sub/dir", insts, choices) {
		t.Fatal("subfolder of public-oss should not require ZDR")
	}
	// Legacy French "exclu" state also works.
	legacyChoices := []InventoryChoice{
		{MachineID: 10, Kind: "repository_zdr", Key: "/home/dev/public-oss", State: "exclu"},
	}
	if LaunchRequiresZDR("public-oss", "", insts, legacyChoices) {
		t.Fatal("legacy exclu state should disable ZDR requirement")
	}

	// Confirmed (or default) repo requires ZDR and blocks non-ZDR tool with 422 zdr_required.
	if !LaunchRequiresZDR("private-app", "", insts, choices) {
		t.Fatal("private-app must require ZDR")
	}
	ref := CheckToolZDRAllowed("codex", "private-app", "", insts, nil, choices)
	if ref == nil || ref.Status != 422 || ref.Code != apiv3.CodeZDRRequired {
		t.Fatalf("CheckToolZDRAllowed(codex, private-app) = %v, want 422 zdr_required", ref)
	}
	if ref := CheckToolZDRAllowed("codex", "public-oss", "", insts, nil, choices); ref != nil {
		t.Fatalf("CheckToolZDRAllowed(codex, public-oss) = %v, want nil", ref)
	}
	if ref := CheckToolZDRAllowed("claude-code", "private-app", "", insts, nil, choices); ref != nil {
		t.Fatalf("CheckToolZDRAllowed(claude-code, private-app) = %v, want nil", ref)
	}

	// SessionRequiresZDR checks both CWD and repo.
	if SessionRequiresZDR("/home/dev/public-oss/pkg", "public-oss", insts, choices) {
		t.Fatal("session in public-oss should not require ZDR")
	}
	if !SessionRequiresZDR("/home/dev/outside", "public-oss", insts, choices) {
		t.Fatal("session with CWD outside declared repos must require ZDR")
	}
	if !SessionRequiresZDR("/home/dev/public-oss", "private-app", insts, choices) {
		t.Fatal("session naming private-app must require ZDR")
	}
	if ref := CheckSessionToolZDRAllowed("opencode", "/home/dev/private-app", "private-app", insts, nil, choices); ref == nil || ref.Code != apiv3.CodeZDRRequired {
		t.Fatalf("CheckSessionToolZDRAllowed(opencode, private-app) = %v, want zdr_required", ref)
	}
}

func TestRepositoryToApprove(t *testing.T) {
	insts := []Installation{
		{
			ID:        1,
			MachineID: 10,
			Tool:      "claude-code",
			Capabilities: []byte(`{"repositories":[
				{"name":"app-a","path":"/home/dev/work/app-a"},
				{"name":"app-b","path":"/home/dev/trusted/app-b"}
			]}`),
		},
	}

	// Unapproved repo -> returned.
	if got := RepositoryToApprove("claude-code", insts, "app-a", "", nil); got == nil || got.Key != "/home/dev/work/app-a" {
		t.Fatalf("expected app-a to require approval, got %+v", got)
	}
	// Confirmed repo -> approved.
	choices := []InventoryChoice{
		{MachineID: 10, Kind: "repository", Key: "/home/dev/work/app-a", State: "confirmed"},
		{MachineID: 10, Kind: "root", Key: "/home/dev/trusted", State: "confirmed"},
		{MachineID: 10, Kind: "trusted_root", Key: "/home/dev/trusted", State: "confirmed"},
	}
	if got := RepositoryToApprove("claude-code", insts, "app-a", "", choices); got != nil {
		t.Fatalf("confirmed app-a should be approved, got %+v", got)
	}
	// Repo under confirmed trusted_root -> approved.
	if got := RepositoryToApprove("claude-code", insts, "app-b", "", choices); got != nil {
		t.Fatalf("app-b under trusted root should be approved, got %+v", got)
	}
	// Explicitly excluded repo under trusted_root -> NOT approved.
	choicesWithExcl := append(choices, InventoryChoice{
		MachineID: 10, Kind: "repository", Key: "/home/dev/trusted/app-b", State: "excluded",
	})
	if got := RepositoryToApprove("claude-code", insts, "app-b", "", choicesWithExcl); got == nil {
		t.Fatal("explicitly excluded app-b must require approval even under trusted root")
	}
}

func TestRepositoryToApproveHoldsForEveryTool(t *testing.T) {
	caps := []byte(`{"repositories":["app-a",
		{"name":"app-a","path":"/home/dev/work/app-a"},
		{"name":"app-b","path":"/home/dev/work/app-b"},
		{"name":"nested","path":"/home/dev/work/app-a/nested"}
	]}`)
	choices := []InventoryChoice{
		{Kind: "repository", Key: "/home/dev/work/app-a", State: "confirmed"},
		{Kind: "repository", Key: "/home/dev/work/app-b", State: "excluded"},
		{Kind: "repository", Key: "/home/dev/work/undeclared", State: "excluded"},
	}
	for _, tool := range []string{"claude-code", "cursor-agent", "gemini", "opencode", "vibe", "grok", "zcode", "codex", "any-new-tool"} {
		insts := []Installation{{ID: 1, Tool: tool, Capabilities: caps}}
		for _, tc := range []struct{ repo, folder, want string }{
			// An approved project loses nothing: by name, folder, subfolder or worktree.
			{"app-a", "", ""},
			{"", "/home/dev/work/app-a", ""},
			{"app-a", "/home/dev/work/app-a/.claude/worktrees/x", ""},
			{"app-a", "/home/dev/elsewhere/app-a-wt", ""},
			{"", "/home/dev/unknown", ""},
			{"unknown", "", ""},
			// The others are refused, whichever way they are designated.
			{"app-b", "", "/home/dev/work/app-b"},
			{"", "/home/dev/work/app-b/src", "/home/dev/work/app-b"},
			{"app-a", "/home/dev/work/app-b", "/home/dev/work/app-b"},
			{"app-a", "/home/dev/work/app-a/../app-b", "/home/dev/work/app-b"},
			{"", "/home/dev/work/app-a/nested", "/home/dev/work/app-a/nested"},
			{"", "/home/dev/work/undeclared/src", "/home/dev/work/undeclared"},
		} {
			got := ""
			if r := RepositoryToApprove(tool, insts, tc.repo, tc.folder, choices); r != nil {
				got = r.Key
			}
			if got != tc.want {
				t.Errorf("%s repo=%q folder=%q: got %q, want %q", tool, tc.repo, tc.folder, got, tc.want)
			}
		}
	}
}

func TestLexicalPath(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"/home/dev/app":         "/home/dev/app",
		"/home/dev/a/../b/./c/": "/home/dev/b/c",
		`C:\Sources\a\..\b`:     `C:\Sources\b`,
		`C:/Sources/a/../b`:     `C:\Sources\b`,
	} {
		if got := lexicalPath(in); got != want {
			t.Errorf("lexicalPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanTerminateSessionAndIsProcessDead(t *testing.T) {
	launchers := []int64{50}
	// Operator and machine allowed.
	if !CanTerminateSession(Actor{Kind: ActorOperator, UserID: 1}, 100, 5, nil, launchers) {
		t.Fatal("operator must be allowed to terminate")
	}
	if !CanTerminateSession(Actor{Kind: ActorMachine, UserID: 1, MachineID: 5}, 100, 5, nil, launchers) {
		t.Fatal("the machine of the session must be allowed to terminate")
	}
	if CanTerminateSession(Actor{Kind: ActorMachine, UserID: 1, MachineID: 6}, 100, 5, nil, launchers) {
		t.Fatal("another machine must NOT be allowed to terminate")
	}
	// Self allowed.
	if !CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 100}, 100, 5, nil, nil) {
		t.Fatal("session must be allowed to terminate itself")
	}
	// Launcher allowed.
	if !CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 50}, 100, 5, []int64{50}, launchers) {
		t.Fatal("launcher session must be allowed to terminate spawned session")
	}
	// Successor of launcher (via lineage) allowed.
	if !CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 51}, 100, 5, []int64{51, 50}, launchers) {
		t.Fatal("handoff successor of launcher must be allowed to terminate spawned session")
	}
	// Launcher allowed on successor of spawned session (target lineage inherited launcher 50).
	if !CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 50}, 101, 5, []int64{50}, []int64{100, 50}) {
		t.Fatal("launcher session must be allowed to terminate handoff successor of spawned session")
	}
	// Successor of launcher allowed on successor of spawned session.
	if !CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 51}, 101, 5, []int64{51, 50}, []int64{100, 50}) {
		t.Fatal("handoff successor of launcher must be allowed to terminate handoff successor of spawned session")
	}
	// Unrelated agent session denied even across target handoff lineage.
	if CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 999}, 101, 5, []int64{999}, []int64{100, 50}) {
		t.Fatal("unrelated agent session must NOT be allowed to terminate target session")
	}
	// Target successor cannot terminate its launcher.
	if CanTerminateSession(Actor{Kind: ActorSession, UserID: 1, SessionID: 101}, 50, 5, []int64{100, 101}, nil) {
		t.Fatal("spawned successor must NOT be allowed to terminate its launcher")
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ended := now.Add(-5 * time.Minute)
	if got, ok := ResolveActiveLineageSession(100, []SessionLineageMember{
		{ID: 100, EndedAt: nil},
		{ID: 101, EndedAt: &ended},
	}); !ok || got != 100 {
		t.Fatalf("ResolveActiveLineageSession(origin active) = (%d, %v), want (100, true)", got, ok)
	}
	if got, ok := ResolveActiveLineageSession(100, []SessionLineageMember{
		{ID: 100, EndedAt: &ended},
		{ID: 101, EndedAt: nil},
	}); !ok || got != 101 {
		t.Fatalf("ResolveActiveLineageSession(single handoff) = (%d, %v), want (101, true)", got, ok)
	}
	if got, ok := ResolveActiveLineageSession(100, []SessionLineageMember{
		{ID: 100, EndedAt: &ended},
		{ID: 101, EndedAt: &ended},
		{ID: 102, EndedAt: nil},
	}); !ok || got != 102 {
		t.Fatalf("ResolveActiveLineageSession(double handoff) = (%d, %v), want (102, true)", got, ok)
	}
	if got, ok := ResolveActiveLineageSession(100, []SessionLineageMember{
		{ID: 100, EndedAt: &ended},
		{ID: 101, EndedAt: &ended},
	}); ok || got != 0 {
		t.Fatalf("ResolveActiveLineageSession(all ended) = (%d, %v), want (0, false)", got, ok)
	}
	stale := now.Add(-30 * time.Minute)
	recent := now.Add(-1 * time.Minute)

	// Stale -> dead.
	if !IsSessionProcessDead(SessionTerminationState{LastSeenAt: stale}, nil, "", now, DeadSessionInactiveAfter) {
		t.Fatal("stale session should be considered dead")
	}
	// Stale WITH delivery blocked -> NOT dead (unreachable).
	if IsSessionProcessDead(SessionTerminationState{
		LastSeenAt:      stale,
		DeliveryBlocked: "permission pending",
	}, nil, "", now, DeadSessionInactiveAfter) {
		t.Fatal("delivery-blocked session must NOT be considered dead")
	}
	// Recent activity -> NOT dead.
	if IsSessionProcessDead(SessionTerminationState{LastSeenAt: recent}, nil, "", now, DeadSessionInactiveAfter) {
		t.Fatal("recently active session must NOT be considered dead")
	}
	// Zero LastSeenAt (unset) -> NOT dead.
	if IsSessionProcessDead(SessionTerminationState{}, nil, "", now, DeadSessionInactiveAfter) {
		t.Fatal("unset LastSeenAt must NOT be considered dead")
	}
}
