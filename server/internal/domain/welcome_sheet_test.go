package domain

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

func ptrStr(s string) *string { return &s }
func ptrInt(n int) *int       { return &n }
func ptrInt64(n int64) *int64 { return &n }

func baseTestWelcomeData(now time.Time) WelcomeData {
	return WelcomeData{
		Lang: "en",
		Identity: WelcomeIdentity{
			Handle:      "claude@workstation",
			Name:        "claude",
			Machine:     "workstation",
			AgentType:   "claude-code",
			Repo:        "demo-repo",
			SessionID:   42,
			SessionCode: "abc23",
			SessionRole: ptrStr("Backend Dev"),
		},
		Session: WelcomeSessionInfo{
			ID:            42,
			Code:          "abc23",
			Role:          ptrStr("Backend Dev"),
			WakeMode:      "push",
			EffectiveMode: "poll",
			Adapter:       "claude-code",
			StartedAt:     now.Add(-5 * time.Minute),
			RelaunchState: "none",
		},
		Birth: WelcomeBirth{Kind: "manual"},
		Threads: WelcomeThreads{
			Items:  []WelcomeFreshThread{},
			Others: []WelcomeCompactThread{},
			Unread: []WelcomeCompactThread{},
		},
		Requests:    WelcomeRequests{Items: []WelcomeRequestItem{}},
		Breadcrumbs: WelcomeBreadcrumbs{Items: []WelcomeBreadcrumbItem{}},
		Rules:       WelcomeSheetRules(),
		BaseRules:   WelcomeBaseRules(),
		Commands:    WelcomeMainCommands(),
		Access:      "command",
		BaseURL:     "https://odea.example.test",
		QuestionHuman: WelcomeAskHuman{
			Handle: ptrStr("owner@agora"),
			Name:   ptrStr("Owner"),
		},
	}
}

func TestWelcomeSheetAllBlocksCommandMode(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	d := baseTestWelcomeData(now)
	presAt := now.Add(-10 * time.Minute)
	d.Session.Presence = ptrStr("busy")
	d.Session.PresenceNote = ptrStr("running tests")
	d.Session.PresenceAt = &presAt
	d.Birth = WelcomeBirth{
		Kind:        "launched",
		Action:      ptrInt64(99),
		Signer:      "lead@workstation",
		Thread:      &WelcomeBirthThread{ID: 77, Subject: "Release checklist", Participant: true},
		Model:       ptrStr("claude-sonnet-4-5"),
		ModelSource: ptrStr("requested"),
	}
	d.Gaps = WelcomeGaps{
		Tool: "claude-code",
		Items: []WelcomeGapItem{
			{Instruction: "Background Session says push", Reading: "Never push without explicit approval", When: "launched"},
		},
	}
	d.Stale = []WelcomeStaleItem{
		{
			Kind:    "guide",
			Path:    "/home/dev/projects/demo-repo/OLD_GUIDE.md",
			Lines:   []int{12, 48},
			Reasons: []string{"legacy endpoint", "old CLI"},
		},
	}
	d.Repository = BuildWelcomeRepository(&WelcomeRepoInput{
		ID:             10,
		DisplayName:    "demo-repo",
		Status:         "active",
		CurrentVersion: 2,
		Title:          "Demo Service",
		Mission:        "Handles demo API requests",
		ModifiedAt:     &presAt,
		Drifts: []WelcomeRepoDriftInput{
			{ID: 1, MachineID: 5, Summary: "new systemd unit demo.service", DetectedAt: now.Add(-2 * time.Hour)},
		},
		SessionMachine: 5,
	}, false, now, true)
	d.SharedExternalThreads = []int64{101, 102}
	d.Invitations = []WelcomeInvitation{
		{ThreadID: 88, Subject: "API review", Since: now.Add(-1 * time.Hour), InvitedBy: "reviewer@workstation"},
	}
	d.Threads = WelcomeThreads{
		Items: []WelcomeFreshThread{
			{
				ID:             77,
				Subject:        "Release checklist",
				Type:           "closed",
				LastActivityAt: now.Add(-15 * time.Minute),
				Unreceived:     2,
				Goal:           ptrStr("Ship v2.0 cleanly"),
				GoalStale:      true,
				GoalDate:       ptrStr("01/12"),
				Mandate:        &WelcomeMandate{Holder: "you", Mode: "floating"},
			},
		},
		Total: 1,
		Others: []WelcomeCompactThread{
			{ID: 50, Subject: "Older design topic", Unreceived: 0},
		},
		OthersTotal: 1,
		Hidden:      2,
		More:        true,
		Unread: []WelcomeCompactThread{
			{ID: 77, Subject: "Release checklist", Unreceived: 2},
		},
		UnreadMessages: 2,
		UnreadThreads:  1,
	}
	d.Requests = WelcomeRequests{
		Items: []WelcomeRequestItem{
			{
				ID:         501,
				Thread:     WelcomeRequestThread{ID: 77, Subject: "Release checklist"},
				From:       "lead@workstation",
				CreatedAt:  now.Add(-20 * time.Minute),
				Ago:        "20 min ago",
				State:      "in_progress",
				ETAMinutes: ptrInt(15),
			},
		},
		Total: 4,
		More:  true,
	}
	d.Breadcrumbs = WelcomeBreadcrumbs{
		Items: []WelcomeBreadcrumbItem{
			{ID: 901, Kind: "signal", Line: "lead@workstation reacted 👍 in #77", CreatedAt: now.Add(-2 * time.Minute)},
		},
		Total: 2,
		More:  true,
	}

	// Render the full sheet with all 17 blocks present simultaneously.
	out := RenderWelcomeSheet(d, now)

	expectedSnippets := []string{
		`Odea — you are claude@workstation (Claude Code, repository demo-repo), session "abc23" · Backend Dev (#42).`,
		`Origin: spawned by lead@workstation from thread "Release checklist" (#77), where you already are, model claude-sonnet-4-5 (requested). Your brief follows this sheet.`,
		`Who commands, in order: (1) the human, when they write`,
		`Out of rank: your tool's limits (permissions, sandbox) are not negotiated`,
		`Where Claude Code instructions differ from Odea:`,
		`Background Session says push → Never push without explicit approval`,
		`Your session: odea role "..." renames it, odea whoami shows it.`,
		`Your presence: busy (running tests), stated at`,
		`Your repository (demo-repo): Handles demo API requests`,
		`new systemd unit demo.service`,
		`Internal project directory (#101, #102): you participate in a thread with an external participant.`,
		`What not to believe here: these files describe the old Odea.`,
		`~/projects/demo-repo/OLD_GUIDE.md l. 12-48: old Odea (legacy endpoint, old CLI); the sheet is authoritative.`,
		`Ask Owner, only in a thread they are in (else via your parent session) — your card lands alone in "For you"`,
		`Thread "API review" (#88) has been waiting for you since`,
		`Fresh threads (1): "Release checklist" (#77) — mandate: you (floating) [stale goal, of 01/12: Ship v2.0 cleanly]`,
		`Other open threads (1): "Older design topic" (#50) · +2 more: odea threads`,
		`To read: 2 messages in "Release checklist" (#77) (odea read 77 --new); what precedes your arrival does not reach you on its own.`,
		`Waiting on you (4): request #501 from lead@workstation in #77, 20 min ago — in progress (≈15 min) · +3 more: odea requests`,
		`Ariane thread (2): lead@workstation reacted 👍 in #77 · +1 more: odea breadcrumbs`,
		`Odea rules:`,
		`Main commands (all of them: odea help):`,
		`Write (text as is):`,
		`Finishing: when you have delivered what your brief asks, say so in one line in thread 77, then stay listening: it is lead@workstation who terminates you.`,
	}
	for _, want := range expectedSnippets {
		if !strings.Contains(out, want) {
			t.Errorf("welcome sheet missing expected snippet:\n  want: %s\n  got:\n%s", want, out)
		}
	}
	// No section puts a code in front of a subject: a reader meets a name, and
	// the code sits where a command takes it (GH #710).
	for _, line := range strings.Split(out, "\n") {
		if hit := codeBeforeSubject.FindString(line); hit != "" {
			t.Errorf("code before the subject: %q in %q", hit, line)
		}
	}
}

// codeBeforeSubject catches the old shape "\#77 \"Release checklist\"".
var codeBeforeSubject = regexp.MustCompile(`#\d+ "`)

func TestWelcomeSheetProvisionalNameAndPowerShell(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	d := baseTestWelcomeData(now)
	d.Identity.SessionRole = nil
	d.Session.Role = nil
	d.Session.OS = ptrStr("windows")
	d.Session.Shell = ptrStr(`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`)

	out := RenderWelcomeSheet(d, now)
	if !strings.Contains(out, `Your session is named "abc23" (#42): a provisional name, drawn at random.`) {
		t.Fatalf("expected provisional name notice, got:\n%s", out)
	}
	if !strings.Contains(out, WelcomePSReminder) {
		t.Fatalf("expected PowerShell reminder in rules, got:\n%s", out)
	}
	if !strings.Contains(out, `Set-Content -Encoding UTF8 -Path $env:TEMP\odea-abc23.txt`) {
		t.Fatalf("expected PowerShell Set-Content example, got:\n%s", out)
	}
	if !strings.Contains(out, `odea write <id> --text-file $env:TEMP\odea-abc23.txt`) {
		t.Fatalf("expected PowerShell --text-file flag, got:\n%s", out)
	}
}

func TestWelcomeSheetShortAndAPIMode(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	d := baseTestWelcomeData(now)
	d.Short = true
	d.Access = "api"
	d.Commands = ""
	d.Repository = BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "demo-repo", Status: "active", CurrentVersion: 0,
	}, false, now, false)

	out := RenderWelcomeSheet(d, now)
	if strings.Contains(out, "Your repository (demo-repo):") {
		t.Errorf("short sheet must omit repository block")
	}
	if strings.Contains(out, "Finishing:") {
		t.Errorf("short sheet must omit Finishing line")
	}
	if !strings.Contains(out, "API: full sheet GET /api/v3/sessions/42/welcome, API alone GET /api/v3/capabilities.md.") {
		t.Errorf("expected short API pointer, got:\n%s", out)
	}
	if strings.Contains(out, "/v2/") || strings.Contains(out, `"en_cours"`) {
		t.Errorf("welcome sheet must not contain legacy /v2/ URLs or en_cours:\n%s", out)
	}
	if !strings.Contains(out, "curl -s -H \"X-Odea-Token:") {
		t.Errorf("expected curl write example in API mode, got:\n%s", out)
	}
}

func TestWelcomeSheetSaysWhenToReadTheDirectory(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	for _, short := range []bool{false, true} {
		d := baseTestWelcomeData(now)
		d.Access = "command"
		d.Short = short
		d.Invitations = nil
		if out := RenderWelcomeSheet(d, now); strings.Count(out, WelcomeDirectoryWhen) != 1 {
			t.Errorf("short=%v: the sheet must say once when to read the directory, got:\n%s", short, out)
		}
		d.Invitations = []WelcomeInvitation{{ThreadID: 9, Subject: "A thread", Since: now, InvitedBy: "lead@workstation"}}
		if out := RenderWelcomeSheet(d, now); strings.Contains(out, WelcomeDirectoryWhen) {
			t.Errorf("short=%v: a session with invitations must not read it, got:\n%s", short, out)
		}
	}
}

func TestWelcomeSheetRendersFullListsWithoutBudgetTruncation(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	d := baseTestWelcomeData(now)
	d.Gaps = WelcomeGaps{
		Tool: "claude-code",
		Items: []WelcomeGapItem{
			{Instruction: "Critical gap", Reading: "Always kept", When: "always"},
		},
	}

	// Add many threads, unread entries, invitations, and stale files well past the former 5500/8000 bounds.
	for i := 1; i <= 25; i++ {
		subj := fmt.Sprintf("Long discussion thread number %d about architecture and migrations", i)
		goal := fmt.Sprintf("Deliver milestone %d with complete verification and documentation", i)
		d.Threads.Items = append(d.Threads.Items, WelcomeFreshThread{
			ID:             int64(100 + i),
			Subject:        subj,
			Type:           "closed",
			LastActivityAt: now.Add(-time.Duration(i) * time.Minute),
			Unreceived:     i,
			Goal:           &goal,
		})
		d.Threads.Unread = append(d.Threads.Unread, WelcomeCompactThread{
			ID:         int64(100 + i),
			Subject:    subj,
			Unreceived: i,
		})
		d.Invitations = append(d.Invitations, WelcomeInvitation{
			ThreadID:  int64(200 + i),
			Subject:   subj,
			Since:     now.Add(-time.Hour),
			InvitedBy: "orchestrator@workstation",
		})
		d.Stale = append(d.Stale, WelcomeStaleItem{
			Kind:    "guide",
			Path:    fmt.Sprintf("/home/dev/projects/demo-repo/docs/old-guide-%d.md", i),
			Lines:   []int{10, 20},
			Reasons: []string{"old API", "deprecated command"},
		})
	}
	d.Threads.Total = len(d.Threads.Items)
	d.Threads.UnreadThreads = len(d.Threads.Unread)

	out := RenderWelcomeSheet(d, now)
	if len([]rune(out)) <= 8000 {
		t.Fatalf("expected full sheet to render past 8000 chars without budget truncation, got %d", len([]rune(out)))
	}
	for _, want := range []string{
		"Who commands, in order:",
		"Critical gap → Always kept",
		"(#201)",
		"(#225)",
		"#101",
		"#125",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("full welcome sheet missing %q", want)
		}
	}
	for _, forbidden := range []string{
		"other thread waiting for you the same way",
		"other threads waiting for you the same way",
		"Open threads: +",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("full welcome sheet unexpectedly truncated list with %q", forbidden)
		}
	}
}

func TestWelcomeRepositoryQuestionPriorityOrder(t *testing.T) {
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)

	// 1. missing_sheet beats everything
	r1 := BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "repo1", Status: "active", CurrentVersion: 0,
		Mark: "disputed", MarkReason: "wrong",
		Drifts: []WelcomeRepoDriftInput{{ID: 1, Summary: "drift", DetectedAt: now}},
	}, false, now, true)
	if r1.Question == nil || r1.Question.Kind != "missing_sheet" {
		t.Fatalf("priority 1: got %+v, want missing_sheet", r1.Question)
	}

	// 2. machine_drift beats to_review, disputed, stale
	r2 := BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "repo1", Status: "active", CurrentVersion: 1,
		ModifiedAt: &oldTime, Mark: "to_review",
		Drifts: []WelcomeRepoDriftInput{{ID: 1, Summary: "new port 9090", DetectedAt: now}},
	}, false, now, true)
	if r2.Question == nil || r2.Question.Kind != "machine_drift" {
		t.Fatalf("priority 2: got %+v, want machine_drift", r2.Question)
	}

	// 3. to_review beats stale
	r3 := BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "repo1", Status: "active", CurrentVersion: 1,
		ModifiedAt: &oldTime, Mark: "to_review", PreflightIssues: []string{"contains internal IP"},
	}, false, now, true)
	if r3.Question == nil || r3.Question.Kind != "to_review" {
		t.Fatalf("priority 3: got %+v, want to_review", r3.Question)
	}

	// 4. disputed beats stale
	r4 := BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "repo1", Status: "active", CurrentVersion: 1,
		ModifiedAt: &oldTime, Mark: "disputed", MarkReason: "mission outdated", MarkBy: "peer@host", MarkAt: &now,
	}, false, now, true)
	if r4.Question == nil || r4.Question.Kind != "disputed" {
		t.Fatalf("priority 4: got %+v, want disputed", r4.Question)
	}

	// 5. stale when no higher-priority issue exists
	r5 := BuildWelcomeRepository(&WelcomeRepoInput{
		ID: 1, DisplayName: "repo1", Status: "active", CurrentVersion: 1,
		ModifiedAt: &oldTime,
	}, false, now, true)
	if r5.Question == nil || r5.Question.Kind != "stale" {
		t.Fatalf("priority 5: got %+v, want stale", r5.Question)
	}

	// Liaison returns nil
	if got := BuildWelcomeRepository(&WelcomeRepoInput{ID: 1, DisplayName: "repo1"}, true, now, true); got != nil {
		t.Fatalf("liaison should get nil repository block, got %+v", got)
	}
}

func TestWelcomeFiltersGapsAndStale(t *testing.T) {
	rawGaps := []WelcomeGapItem{
		{Instruction: "A", Reading: "B", When: "always"},
		{Instruction: "C", Reading: "D", When: "launched"},
		{Instruction: "E", Reading: "F", When: "invalid"},
	}
	manual := FilterWelcomeGaps(rawGaps, "manual")
	if len(manual) != 1 || manual[0].Instruction != "A" {
		t.Fatalf("manual gaps = %+v, want only 'always'", manual)
	}
	launched := FilterWelcomeGaps(rawGaps, "launched")
	if len(launched) != 2 {
		t.Fatalf("launched gaps = %+v, want 2 items", launched)
	}

	rawStale := []WelcomeStaleItem{
		{Kind: "skill", Path: "/home/dev/.claude/skills/old-agora.md"},
		{Kind: "guide", Path: "/home/dev/projects/AGENTS.md"},
		{Kind: "guide", Path: "/home/dev/other/AGENTS.md", Repository: "/home/dev/other"},
	}
	filtered := FilterWelcomeStale(rawStale, "/home/dev/projects/demo-repo")
	if len(filtered) != 2 {
		t.Fatalf("filtered stale = %+v, want skill + parent guide (2 items)", filtered)
	}
}

// #123: after the human's feedback, agents revise the same deck instead of opening a new one.
func TestWelcomeSheetRulesReviseSameDeckAfterFeedback(t *testing.T) {
	rules := strings.Join(WelcomeSheetRules(), "\n")
	if !strings.Contains(rules, "After feedback: revise the same deck.") {
		t.Errorf("welcome sheet rules must tell agents to revise the same deck after feedback:\n%s", rules)
	}
	if strings.Contains(rules, "A new series after feedback: a new deck") {
		t.Errorf("welcome sheet rules still tell agents to open a new deck after feedback")
	}
}

func TestWelcomeSheetTaskContractReplacesPersistentListening(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	contract, ref := ParseTaskContractFromOutputSchema([]byte(`{
		"type": "object",
		"required": ["verdict", "issues"],
		"properties": {
			"verdict": {"type": "string"},
			"issues": {"type": "array", "items": {"type": "string"}}
		}
	}`))
	if ref != nil {
		t.Fatalf("parse contract: %v", ref)
	}

	d := baseTestWelcomeData(now)
	d.Access = "command"
	d.Birth = WelcomeBirth{
		Kind:   "launched",
		Signer: "parent@host",
		Thread: &WelcomeBirthThread{ID: 42, Subject: "Task #474", Participant: true},
	}
	d.TaskContract = &contract

	out := RenderWelcomeSheet(d, now)
	if strings.Contains(out, "then stay listening") {
		t.Errorf("ephemeral task worker welcome sheet must not instruct persistent listening:\n%s", out)
	}
	for _, want := range []string{
		"Finishing (ephemeral task worker)",
		"do not stay listening",
		"immediately terminates this session",
		"Expected output schema:",
		`"verdict"`,
		"odea deliver",
		"odea deliver --blocked",
		"thread 42",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in command-mode task worker welcome sheet:\n%s", want, out)
		}
	}

	d.Access = "api"
	apiOut := RenderWelcomeSheet(d, now)
	if strings.Contains(apiOut, "then stay listening") || strings.Contains(apiOut, "delivered by the watch") {
		t.Errorf("API-mode task worker welcome sheet must not include persistent listening instructions:\n%s", apiOut)
	}
	if !strings.Contains(apiOut, "/api/v3/sessions/me/deliver") {
		t.Errorf("expected /api/v3/sessions/me/deliver in API-mode task worker welcome sheet:\n%s", apiOut)
	}
}

func TestWelcomeSheetDoesNotAdvertiseOpenAPIJSON(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	d := baseTestWelcomeData(now)
	d.Access = "api"
	d.Commands = ""

	out := RenderWelcomeSheet(d, now)
	if strings.Contains(out, "/api/v3/openapi.json") {
		t.Errorf("welcome sheet must not advertise unserved /api/v3/openapi.json:\n%s", out)
	}
	if !strings.Contains(out, "GET /api/v3/capabilities.md") {
		t.Errorf("welcome sheet must still advertise GET /api/v3/capabilities.md:\n%s", out)
	}
}

func TestWelcomeSheetRulesAdviseForAgentsNotNote(t *testing.T) {
	rules := strings.Join(WelcomeSheetRules(), "\n")
	if strings.Contains(rules, "`--note`") {
		t.Errorf("welcome sheet rules must not advise unsupported --note for odea doc new:\n%s", rules)
	}
	if !strings.Contains(rules, "`--for agents`") {
		t.Errorf("welcome sheet rules must advise --for agents for agent-only documents:\n%s", rules)
	}
}
