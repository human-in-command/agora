package domain

import (
	"testing"
	"time"
)

func TestRepoPathKey(t *testing.T) {
	cases := map[string]string{
		`C:/Users/louis/alien-control`:  `c:\users\louis\alien-control`,
		`c:\users\louis\alien-control`:  `c:\users\louis\alien-control`,
		`C:\Users\Louis\Alien-Control\`: `c:\users\louis\alien-control`,
		`C:/Sources/Cursor-WS//`:        `c:\sources\cursor-ws`,
		` D:\Work `:                     `d:\work`,
		`C:\`:                           `c:\`,
		`\\Server\Share\Repo`:           `\\server\share\repo`,
		`/home/Dev/Agora`:               `/home/Dev/Agora`,
		`/home/Dev/Agora/`:              `/home/Dev/Agora`,
		`/`:                             `/`,
		`agora`:                         `agora`,
		``:                              ``,
	}
	for in, want := range cases {
		if got := RepoPathKey(in); got != want {
			t.Errorf("RepoPathKey(%q) = %q, want %q", in, got, want)
		}
	}
	if !SameRepoPath(`C:/Users/louis/alien-control`, `c:\users\louis\alien-control\`) {
		t.Error("SameRepoPath must ignore case and separators on Windows")
	}
	if SameRepoPath(`/home/dev/Agora`, `/home/dev/agora`) {
		t.Error("SameRepoPath must keep POSIX case")
	}
	if got := CanonicalRepoPathKey(`C:/Users/louis/alien-control/`); got != `c:\users\louis\alien-control` {
		t.Errorf("CanonicalRepoPathKey = %q", got)
	}
}

func TestUnderRootPathWindowsSpellings(t *testing.T) {
	if !UnderRootPath(`C:/Users/louis/alien-control`, `c:\users\louis`) {
		t.Error("child under root must match across case and separators")
	}
	if UnderRootPath(`C:/Users/louisa/x`, `c:\users\louis`) {
		t.Error("sibling prefix must not match")
	}
	if UnderRootPath(`/c/users/louis/x`, `c:\users\louis`) {
		t.Error("POSIX and Windows paths never match")
	}
	if !PathUnderRoot(`C:/Sources/agora-essais/cursor-ws`, `C:\Sources`) {
		t.Error("PathUnderRoot must ignore Windows case")
	}
}

func TestCheckRepositoryApprovalIgnoresWindowsSpelling(t *testing.T) {
	choices := []InventoryChoice{{Kind: "repository", Key: `c:\users\louis\alien-control`, State: "confirmed"}}
	for _, p := range []string{`C:/Users/louis/alien-control`, `C:\Users\louis\alien-control\`, `c:/users/louis/alien-control`} {
		if ok, _ := CheckRepositoryApproval(p, choices); !ok {
			t.Errorf("CheckRepositoryApproval(%q) = false, want true", p)
		}
		if !isRepositoryApproved(CanonicalRepoPathKey(p), choices) {
			t.Errorf("isRepositoryApproved(%q) = false, want true", p)
		}
	}
	if ok, _ := CheckRepositoryApproval(`/home/louis/alien-control`, choices); ok {
		t.Error("a POSIX path must not match a Windows key")
	}
	roots := []InventoryChoice{
		{Kind: "root", Key: `C:\Sources`, State: "confirmed"},
		{Kind: "trusted_root", Key: `C:\Sources`, State: "confirmed"},
	}
	if ok, root := CheckRepositoryApproval(`c:/sources/agora-essais/cursor-ws`, roots); !ok || root == "" {
		t.Errorf("trusted root must approve across spellings, got %v %q", ok, root)
	}
	if RepositoryRequiresZDR(`C:/Users/louis/alien-control`, []InventoryChoice{{Kind: "repository_zdr", Key: `c:\users\louis\alien-control`, State: "excluded"}}) {
		t.Error("ZDR exclusion must match across spellings")
	}
	presences := []RepositoryPresence{{MachineID: 7, Path: `C:\Users\louis\alien-control`}}
	if ComputeZDRRequired(presences, map[int64]map[string]string{7: {`c:\users\louis\alien-control`: "excluded"}}) {
		t.Error("ComputeZDRRequired must match across spellings")
	}
}

func TestCollapseAndAlignChoiceSpellings(t *testing.T) {
	old := time.Date(2026, 10, 9, 21, 0, 0, 0, time.UTC)
	recent := old.Add(24 * time.Hour)
	choices := []InventoryChoice{
		{ID: 1, Kind: "trusted_root", Key: `C:\Users\louis`, State: "excluded", DecidedAt: old},
		{ID: 2, Kind: "tool", Key: "claude-code", State: "confirmed", DecidedAt: old},
		{ID: 3, Kind: "trusted_root", Key: `c:\users\louis`, State: "confirmed", DecidedAt: recent},
		{ID: 4, Kind: "root", Key: `C:\Users\louis`, State: "confirmed", DecidedAt: old},
	}
	got := CollapseChoiceSpellings(choices)
	if len(got) != 3 || got[0].ID != 2 || got[1].ID != 3 || got[2].ID != 4 {
		t.Fatalf("CollapseChoiceSpellings = %+v", got)
	}
	if ok, _ := CheckRepositoryApproval(`C:/Users/louis/alien-control`, choices); !ok {
		t.Error("the latest trusted_root decision must win")
	}
	aligned := AlignChoiceSpellings(choices)
	if aligned[0].Key != `C:\Users\louis` || aligned[0].State != "confirmed" {
		t.Errorf("old spelling must carry the latest state, got %+v", aligned[0])
	}
	if choices[0].State != "excluded" {
		t.Error("AlignChoiceSpellings must not mutate its input")
	}
}
