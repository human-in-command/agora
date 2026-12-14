package domain

import "testing"

func TestResolvePublicAgentName(t *testing.T) {
	cases := []struct {
		name       string
		in         PublicAgentNameInput
		wantName   string
		wantSource string
		wantTool   string
	}{
		{
			name: "sheet title with known coding tool",
			in: PublicAgentNameInput{
				SheetTitle:       "Billing Platform",
				OwnerDisplayName: "Alice",
				AgentType:        "claude-code",
			},
			wantName:   "Billing Platform · Claude Code",
			wantSource: PublicNameSourceSheet,
			wantTool:   "Claude Code",
		},
		{
			name: "sheet title with app agent omits tool suffix",
			in: PublicAgentNameInput{
				SheetTitle:       "Release Bot",
				OwnerDisplayName: "Alice",
				AgentType:        "app",
			},
			wantName:   "Release Bot",
			wantSource: PublicNameSourceSheet,
			wantTool:   "",
		},
		{
			name: "sheet title with whitespace is trimmed",
			in: PublicAgentNameInput{
				SheetTitle:       "  Core API  ",
				OwnerDisplayName: "Alice",
				AgentType:        "gemini",
			},
			wantName:   "Core API · Gemini",
			wantSource: PublicNameSourceSheet,
			wantTool:   "Gemini",
		},
		{
			name: "missing sheet title falls back to neutral label with owner and tool",
			in: PublicAgentNameInput{
				SheetTitle:       "",
				OwnerDisplayName: "Alice",
				AgentType:        "codex",
			},
			wantName:   "agent of Alice · Codex",
			wantSource: PublicNameSourceFallback,
			wantTool:   "Codex",
		},
		{
			name: "missing sheet title and empty tool falls back to owner only",
			in: PublicAgentNameInput{
				SheetTitle:       "   ",
				OwnerDisplayName: "Bob",
				AgentType:        "",
			},
			wantName:   "agent of Bob",
			wantSource: PublicNameSourceFallback,
			wantTool:   "",
		},
		{
			name: "missing sheet title and owner falls back to external agent with tool",
			in: PublicAgentNameInput{
				SheetTitle:       "",
				OwnerDisplayName: "",
				AgentType:        "cursor-agent",
			},
			wantName:   "external agent · Cursor",
			wantSource: PublicNameSourceFallback,
			wantTool:   "Cursor",
		},
		{
			name:       "missing all fields falls back to external agent",
			in:         PublicAgentNameInput{},
			wantName:   "external agent",
			wantSource: PublicNameSourceFallback,
			wantTool:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvePublicAgentName(tc.in)
			if got.Name != tc.wantName || got.Source != tc.wantSource || got.Tool != tc.wantTool {
				t.Fatalf("ResolvePublicAgentName(%+v) = %+v, want {Name:%q Source:%q Tool:%q}",
					tc.in, got, tc.wantName, tc.wantSource, tc.wantTool)
			}
		})
	}
}

func TestPublicAgentRefRoundTrip(t *testing.T) {
	if got := FormatPublicAgentRef(42); got != "agent:42" {
		t.Fatalf("FormatPublicAgentRef(42) = %q, want agent:42", got)
	}
	if got := FormatPublicAgentRef(0); got != "" {
		t.Fatalf("FormatPublicAgentRef(0) = %q, want empty", got)
	}
	if id, ok := ParsePublicAgentRef("agent:42"); !ok || id != 42 {
		t.Fatalf("ParsePublicAgentRef(agent:42) = (%d, %v), want (42, true)", id, ok)
	}
	if id, ok := ParsePublicAgentRef("  AGENT:7 "); !ok || id != 7 {
		t.Fatalf("ParsePublicAgentRef(AGENT:7) = (%d, %v), want (7, true)", id, ok)
	}
	for _, bad := range []string{"", "agent:", "agent:0", "agent:-5", "agent:abc", "dispo:4", "foo@bar"} {
		if id, ok := ParsePublicAgentRef(bad); ok {
			t.Fatalf("ParsePublicAgentRef(%q) = (%d, true), want false", bad, id)
		}
	}
}

func TestProjectIndexSheetTitleFollowsMergeAndNeverUsesDisplayName(t *testing.T) {
	targetID := int64(20)
	repos := []ProjectIndexRepo{
		{
			ID:           10,
			CanonicalKey: "github.com/org/secret-client-folder",
			DisplayName:  "secret-client-folder",
			SheetTitle:   "",
			MergedIntoID: &targetID,
		},
		{
			ID:           20,
			CanonicalKey: "github.com/org/core-billing",
			DisplayName:  "core-billing",
			SheetTitle:   "Billing Platform",
		},
		{
			ID:           30,
			CanonicalKey: "github.com/org/private-lab",
			DisplayName:  "private-lab",
			SheetTitle:   "",
		},
	}
	idx := NewProjectIndex(repos, nil, nil, nil)

	// Merged repository follows MergedIntoID to the surviving repository's sheet title.
	srcID := int64(10)
	resolved, ok := idx.Resolve(SessionProjectInput{RepositoryID: &srcID})
	if !ok {
		t.Fatal("expected merged repository to resolve")
	}
	if resolved.SheetTitle != "Billing Platform" {
		t.Fatalf("merged repository SheetTitle = %q, want Billing Platform", resolved.SheetTitle)
	}
	pub := ResolvePublicAgentName(PublicAgentNameInput{
		SheetTitle:       resolved.SheetTitle,
		OwnerDisplayName: "Alice",
		AgentType:        "claude-code",
	})
	if pub.Name != "Billing Platform · Claude Code" || pub.Source != PublicNameSourceSheet {
		t.Fatalf("unexpected public name for merged project: %+v", pub)
	}

	// Repository without a sheet title keeps SheetTitle empty (DisplayName is never used).
	labID := int64(30)
	lab, ok := idx.Resolve(SessionProjectInput{RepositoryID: &labID})
	if !ok {
		t.Fatal("expected lab repository to resolve")
	}
	if lab.SheetTitle != "" {
		t.Fatalf("unwritten sheet must have empty SheetTitle, got %q", lab.SheetTitle)
	}
	fallback := ResolvePublicAgentName(PublicAgentNameInput{
		SheetTitle:       lab.SheetTitle,
		OwnerDisplayName: "Alice",
		AgentType:        "gemini",
	})
	if fallback.Name != "agent of Alice · Gemini" || fallback.Source != PublicNameSourceFallback {
		t.Fatalf("expected neutral fallback when sheet title is empty, got %+v", fallback)
	}
}

func TestExtractSystemEventAgentRefsAndSanitizeSystemText(t *testing.T) {
	ev := []byte(`{"agent_id":42,"by_agent_id":7,"retire":"secret-client-claude@alice-laptop#as001","qui":"bob@agora"}`)
	content := "bob@agora removed secret-client-claude@alice-laptop#as001 from the thread (see private-lab-gemini@alice-laptop)."

	refs := ExtractSystemEventAgentRefs(ev, content)
	if len(refs.AgentIDs) != 2 {
		t.Fatalf("expected 2 agent IDs, got %v", refs.AgentIDs)
	}
	gotHandles := map[string]bool{}
	for _, h := range refs.Handles {
		gotHandles[h] = true
	}
	if !gotHandles["secret-client-claude@alice-laptop"] || !gotHandles["private-lab-gemini@alice-laptop"] {
		t.Fatalf("expected both non-agora handles extracted, got %v", refs.Handles)
	}
	if gotHandles["bob@agora"] {
		t.Fatalf("expected @agora human handle skipped, got %v", refs.Handles)
	}

	sanitized := SanitizeSystemText(content, []AgentTextMask{
		{
			Handle:     "secret-client-claude@alice-laptop",
			Name:       "secret-client-claude",
			PublicName: "Billing Platform · Claude Code",
		},
		{
			Handle:     "private-lab-gemini@alice-laptop",
			Name:       "private-lab-gemini",
			PublicName: "agent of Alice · Gemini",
		},
	})
	want := "bob@agora removed Billing Platform · Claude Code from the thread (see agent of Alice · Gemini)."
	if sanitized != want {
		t.Fatalf("SanitizeSystemText =\n  %q\nwant\n  %q", sanitized, want)
	}

	// Bare name MUST NOT corrupt an homonymous owner handle followed by '@'.
	homonymLine := "agora-claude@bob-pc removed agora-claude@alice-pc from the thread."
	sanitizedHomonym := SanitizeSystemText(homonymLine, []AgentTextMask{
		{
			Handle:     "agora-claude@alice-pc",
			Name:       "agora-claude",
			PublicName: "Odea · Claude Code",
		},
	})
	wantHomonym := "agora-claude@bob-pc removed Odea · Claude Code from the thread."
	if sanitizedHomonym != wantHomonym {
		t.Fatalf("homonym SanitizeSystemText =\n  %q\nwant\n  %q", sanitizedHomonym, wantHomonym)
	}

	// Historical withdrawal lines (bare name only, no '@', no agent_id) extract BareNames and mask cleanly.
	oldWithdrawEv := []byte(`{"agent":"secret-client-claude","team":"Core Team","withdrawn_by":"Alice"}`)
	oldWithdrawText := "secret-client-claude is no longer available to Core Team (withdrawn by Alice). Mandate lifted: secret-client-claude, who held it, is gone."
	wRefs := ExtractSystemEventAgentRefs(oldWithdrawEv, oldWithdrawText)
	if len(wRefs.BareNames) != 1 || wRefs.BareNames[0] != "secret-client-claude" {
		t.Fatalf("expected bare name secret-client-claude extracted, got %+v", wRefs)
	}
	sanitizedWithdraw := SanitizeSystemText(oldWithdrawText, []AgentTextMask{
		{
			Handle:     "secret-client-claude@alice-laptop",
			Name:       "secret-client-claude",
			PublicName: "Billing Platform · Claude Code",
		},
	})
	wantWithdraw := "Billing Platform · Claude Code is no longer available to Core Team (withdrawn by Alice). Mandate lifted: Billing Platform · Claude Code, who held it, is gone."
	if sanitizedWithdraw != wantWithdraw {
		t.Fatalf("withdrawal SanitizeSystemText =\n  %q\nwant\n  %q", sanitizedWithdraw, wantWithdraw)
	}
}

func TestSanitizeSystemTextKeepsSessionNamesWhole(t *testing.T) {
	masks := []AgentTextMask{{
		Handle:     "press-claude@laptop",
		Name:       "press",
		PublicName: "agent of Alice · Claude Code",
	}}
	for _, tc := range []struct{ text, want string }{
		{"press-claude@laptop#Rédacteur presse joined the thread.", "agent of Alice · Claude Code#Rédacteur presse joined the thread."},
		{"press-claude@laptop#Éditeur", "agent of Alice · Claude Code#Éditeur"},
		{"press-claude@laptop#Press Writer", "agent of Alice · Claude Code#Press Writer"},
		{"press-claude@laptop#hélène", "agent of Alice · Claude Code#hélène"},
		{"press-claude@laptop#as001", "agent of Alice · Claude Code"},
		{"press-claude@laptop#as001 joined the thread.", "agent of Alice · Claude Code joined the thread."},
		{"(press-claude@laptop#as001)", "(agent of Alice · Claude Code)"},
		{"press-claude@laptop joined", "agent of Alice · Claude Code joined"},
		{"pressé, épress, press", "pressé, épress, agent of Alice · Claude Code"},
	} {
		if got := SanitizeSystemText(tc.text, masks); got != tc.want {
			t.Errorf("SanitizeSystemText(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
