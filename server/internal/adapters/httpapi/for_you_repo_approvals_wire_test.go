package httpapi

import (
	"testing"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
)

// The tests of this file prove that the typed repo approval responses and
// event payloads write the exact same bytes as the maps they replaced.

func TestForYouUnapprovedRepoWireUnchanged(t *testing.T) {
	t.Parallel()
	reqAt := time.Date(2026, 12, 10, 9, 0, 0, 42, time.UTC)
	zeroTime := time.Time{}

	formerRepoMap := func(c app.UnapprovedRepoCandidate, spaceSet domain.SpaceSet) map[string]any {
		tools := c.Tools
		if tools == nil {
			tools = []string{}
		}
		var reqAtVal any
		if c.RequestedAt != nil && !c.RequestedAt.IsZero() {
			reqAtVal = c.RequestedAt.UTC().Format(time.RFC3339Nano)
		}
		return map[string]any{
			"machine_id":   c.MachineID,
			"machine":      c.Machine,
			"key":          c.Key,
			"path":         c.Path,
			"name":         c.Name,
			"tools":        tools,
			"requested_at": reqAtVal,
			"spaces":       nonNilStrings(spaceSet.Keys),
			"all_spaces":   spaceSet.AllSpaces,
		}
	}

	cases := []struct {
		name     string
		cand     app.UnapprovedRepoCandidate
		spaceSet domain.SpaceSet
	}{
		{
			name: "with_requested_at_and_html",
			cand: app.UnapprovedRepoCandidate{
				MachineID:   7,
				Machine:     "box-1",
				Key:         "/srv/work/repo<a>&b",
				Path:        "/srv/work/repo<a>&b",
				Name:        "repo<a>&b",
				Tools:       []string{"claude-code", "codex"},
				RequestedAt: &reqAt,
			},
			spaceSet: domain.SpaceSet{Keys: []string{"work"}, AllSpaces: false},
		},
		{
			name: "nil_tools_nil_requested_at_all_spaces",
			cand: app.UnapprovedRepoCandidate{
				MachineID:   8,
				Machine:     "box-2",
				Key:         "/srv/personal/app",
				Path:        "/srv/personal/app",
				Name:        "app",
				Tools:       nil,
				RequestedAt: nil,
			},
			spaceSet: domain.SpaceSet{Keys: nil, AllSpaces: true},
		},
		{
			name: "zero_non_nil_requested_at",
			cand: app.UnapprovedRepoCandidate{
				MachineID:   9,
				Machine:     "box-3",
				Key:         "/srv/empty",
				Path:        "/srv/empty",
				Name:        "empty",
				Tools:       []string{},
				RequestedAt: &zeroTime,
			},
			spaceSet: domain.SpaceSet{Keys: []string{}, AllSpaces: false},
		},
	}

	for _, tc := range cases {
		assertSameWire(t, tc.name, formerRepoMap(tc.cand, tc.spaceSet), unapprovedRepoToJSON(tc.cand, tc.spaceSet))
	}
}

func TestRepoApprovalRequestedEventWireUnchanged(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 10, 9, 5, 0, 0, time.UTC)

	assertSameMarshalBytes(t, "repository.approval_requested",
		map[string]any{
			"machine":      "box-1",
			"key":          "/srv/work/a&b",
			"path":         "/srv/work/a&b",
			"name":         "a<b",
			"tool":         "claude-code",
			"requested_at": at.Format(time.RFC3339Nano),
		},
		repoApprovalRequestedEvent{
			Machine:     "box-1",
			Key:         "/srv/work/a&b",
			Path:        "/srv/work/a&b",
			Name:        "a<b",
			Tool:        "claude-code",
			RequestedAt: at.Format(time.RFC3339Nano),
		},
	)
}

func TestFilterForYouByContextUnapprovedRepos(t *testing.T) {
	t.Parallel()
	payload := &forYouPayloadJSON{
		UnapprovedRepositories: []forYouUnapprovedRepoJSON{
			{MachineID: 1, Key: "/w", Spaces: []string{"work"}},
			{MachineID: 2, Key: "/p", Spaces: []string{"personal"}},
			{MachineID: 3, Key: "/u", Spaces: []string{}},
		},
		Badge: 3,
	}
	filterForYouByContext(payload, "work")
	kept := payload.UnapprovedRepositories
	if len(kept) != 2 || kept[0].Key != "/w" || kept[1].Key != "/u" {
		t.Fatalf("kept = %+v, want /w and /u", kept)
	}
	if payload.Badge != 2 {
		t.Fatalf("badge = %v, want 2", payload.Badge)
	}
}

func TestExtractRepoRefusalInputReadsDetails(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	ref := &domain.Refusal{
		Details: map[string]any{
			"machine":    " box-override ",
			"tool":       " codex ",
			"key":        " /srv/key ",
			"repository": " repo-name ",
		},
	}
	in := extractRepoRefusalInput(domain.Actor{UserID: 3, MachineID: 9}, "m", "t", "r", "c", ref, now)
	if in.MachineName != "box-override" || in.Tool != "codex" || in.RawPath != "/srv/key" || in.RepoName != "repo-name" {
		t.Fatalf("unexpected extracted input: %+v", in)
	}
}
