package domain

import (
	"reflect"
	"testing"
)

func TestProjectIndexResolve(t *testing.T) {
	merged := int64(2)
	repos := []ProjectIndexRepo{
		{ID: 1, CanonicalKey: "forge.test/team/work-app", DisplayName: "pro/work-app", Spaces: []string{"work"}},
		{ID: 2, CanonicalKey: "forge.test/me/game", DisplayName: "perso/game", Spaces: []string{"personal"}},
		{ID: 3, CanonicalKey: "forge.test/me/old-game", DisplayName: "perso/old-game", MergedIntoID: &merged, Spaces: []string{"work"}},
		{ID: 4, CanonicalKey: "local:box:/srv/tool", DisplayName: "infra/tool", Spaces: []string{"personal"}},
		{ID: 5, CanonicalKey: "forge.test/me/notes", DisplayName: "perso/notes", Spaces: []string{"personal"}},
		{ID: 6, CanonicalKey: "forge.test/team/shared-slug", DisplayName: "pro/app", Spaces: []string{"work"}},
		{ID: 7, CanonicalKey: "forge.test/me/shared-slug", DisplayName: "perso/app", Spaces: []string{"personal"}},
	}
	idx := NewProjectIndex(repos,
		map[string]int64{"forge.test/me/game-renamed": 2},
		map[string]string{"git-alias.test": "forge.test"},
		[]ProjectIndexPresence{
			{RepositoryID: 4, MachineID: 7, Path: "/srv/tool"},
			{RepositoryID: 3, MachineID: 7, Path: "/srv/old"},
			{RepositoryID: 5, MachineID: 7, Path: "/srv/other-notes-checkout"},
			{RepositoryID: 6, MachineID: 7, Path: "/srv/work/app"},
			{RepositoryID: 7, MachineID: 7, Path: "/srv/perso/app"},
		})
	id := func(v int64) *int64 { return &v }
	cases := []struct {
		name string
		in   SessionProjectInput
		want int64 // 0: no project
	}{
		{"linked", SessionProjectInput{RepositoryID: id(1)}, 1},
		{"linked to a merged project: its target", SessionProjectInput{RepositoryID: id(3)}, 2},
		{"linked to a foreign repository: nothing, whatever the name", SessionProjectInput{RepositoryID: id(99), AgentRepo: "game"}, 0},
		{"remote through a forge host alias", SessionProjectInput{Remote: "https://git-alias.test/team/work-app.git"}, 1},
		{"scp remote through a key alias", SessionProjectInput{Remote: "git@forge.test:me/game-renamed.git"}, 2},
		{"remote of a merged project", SessionProjectInput{Remote: "ssh://git@forge.test/me/old-game"}, 2},
		{"git root under a presence (longest wins)", SessionProjectInput{RepoRoot: "/srv/tool/sub", MachineID: 7}, 4},
		{"a folder declared on another machine matches before the name", SessionProjectInput{CWD: "/srv/tool", MachineID: 8, AgentRepo: "notes"}, 4},
		{"cross-machine presence beats another repo sharing the same basename", SessionProjectInput{CWD: "/srv/perso/app", MachineID: 8}, 7},
		{"a working directory named like a project matches even when another presence path exists", SessionProjectInput{CWD: "/home/me/notes", MachineID: 8}, 5},
		{"agent repository name", SessionProjectInput{AgentRepo: "Notes"}, 5},
		{"unknown repository: nothing", SessionProjectInput{Remote: "https://github.test/other/visum.git", AgentRepo: "visum"}, 0},
	}
	for _, c := range cases {
		got, ok := idx.Resolve(c.in)
		if c.want == 0 {
			if ok {
				t.Errorf("%s: got project %d, want none", c.name, got.ID)
			}
			continue
		}
		if !ok || got.ID != c.want {
			t.Errorf("%s: got %d (%v), want %d", c.name, got.ID, ok, c.want)
		}
	}
	var nilIdx *ProjectIndex
	if _, ok := nilIdx.Resolve(SessionProjectInput{AgentRepo: "notes"}); ok {
		t.Error("a nil index resolves nothing")
	}
}

func TestDeriveThreadContext(t *testing.T) {
	t.Parallel()
	work := ProjectIndexRepo{ID: 1, DisplayName: "pro/work-app", Spaces: []string{"work"}}
	perso := ProjectIndexRepo{ID: 2, DisplayName: "perso/game", Spaces: []string{"personal"}}
	dual := ProjectIndexRepo{ID: 3, DisplayName: "shared/platform", Spaces: []string{"personal", "work"}}
	untagged := ProjectIndexRepo{ID: 4, DisplayName: "misc/tool", Spaces: nil}
	everywhere := ProjectIndexRepo{ID: 5, DisplayName: "shared/launcher", AllSpaces: true}

	cases := []struct {
		name         string
		current      []ProjectIndexRepo
		historical   []ProjectIndexRepo
		hasCurrent   bool
		wantSpaces   SpaceSet
		wantProjects []string
	}{
		{
			name:         "active participant overrides departed historical project",
			current:      []ProjectIndexRepo{perso},
			historical:   []ProjectIndexRepo{perso, work},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{"personal"}},
			wantProjects: []string{"perso/game"},
		},
		{
			name:         "fallback to history when the thread has no active participant",
			current:      nil,
			historical:   []ProjectIndexRepo{work, perso, work},
			wantSpaces:   SpaceSet{Keys: []string{"personal", "work"}},
			wantProjects: []string{"perso/game", "pro/work-app"},
		},
		{
			name:         "dual-space project plus single-space active participant",
			current:      []ProjectIndexRepo{dual, work},
			historical:   []ProjectIndexRepo{dual, work, perso},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{"personal", "work"}},
			wantProjects: []string{"pro/work-app", "shared/platform"},
		},
		{
			name:         "unclassified active project does not erase classified project",
			current:      []ProjectIndexRepo{perso, untagged},
			historical:   []ProjectIndexRepo{perso, untagged},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{"personal"}},
			wantProjects: []string{"misc/tool", "perso/game"},
		},
		{
			name:         "all_spaces project marks thread all_spaces",
			current:      []ProjectIndexRepo{work, everywhere},
			historical:   []ProjectIndexRepo{work, everywhere},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{"work"}, AllSpaces: true},
			wantProjects: []string{"pro/work-app", "shared/launcher"},
		},
		{
			name:         "only unclassified project stays unclassified",
			current:      []ProjectIndexRepo{untagged},
			historical:   []ProjectIndexRepo{untagged},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{}},
			wantProjects: []string{"misc/tool"},
		},
		{
			name:         "active participants without a project: unclassified, history ignored",
			current:      nil,
			historical:   []ProjectIndexRepo{perso, work},
			hasCurrent:   true,
			wantSpaces:   SpaceSet{Keys: []string{}},
			wantProjects: []string{},
		},
		{
			name:         "empty current and history",
			current:      nil,
			historical:   nil,
			wantSpaces:   SpaceSet{Keys: []string{}},
			wantProjects: []string{},
		},
	}
	for _, tc := range cases {
		gotSpaces, gotProjects := DeriveThreadContext(tc.current, tc.historical, tc.hasCurrent)
		if !reflect.DeepEqual(gotSpaces, tc.wantSpaces) || !reflect.DeepEqual(gotProjects, tc.wantProjects) {
			t.Errorf("%s: got (%+v, %v), want (%+v, %v)", tc.name, gotSpaces, gotProjects, tc.wantSpaces, tc.wantProjects)
		}
	}
}
