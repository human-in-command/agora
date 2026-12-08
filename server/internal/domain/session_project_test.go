package domain

import "testing"

func TestProjectIndexResolve(t *testing.T) {
	merged := int64(2)
	repos := []ProjectIndexRepo{
		{ID: 1, CanonicalKey: "forge.test/team/work-app", DisplayName: "pro/work-app", ContextTags: []string{"work"}},
		{ID: 2, CanonicalKey: "forge.test/me/game", DisplayName: "perso/game", ContextTags: []string{"personal"}},
		{ID: 3, CanonicalKey: "forge.test/me/old-game", DisplayName: "perso/old-game", MergedIntoID: &merged, ContextTags: []string{"work"}},
		{ID: 4, CanonicalKey: "local:box:/srv/tool", DisplayName: "infra/tool", ContextTags: []string{"personal"}},
		{ID: 5, CanonicalKey: "forge.test/me/notes", DisplayName: "perso/notes", ContextTags: []string{"personal"}},
	}
	idx := NewProjectIndex(repos,
		map[string]int64{"forge.test/me/game-renamed": 2},
		map[string]string{"git-alias.test": "forge.test"},
		[]ProjectIndexPresence{{RepositoryID: 4, MachineID: 7, Path: "/srv/tool"}, {RepositoryID: 3, MachineID: 7, Path: "/srv/old"}})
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
		{"a folder declared on another machine matches in the last step, before the name", SessionProjectInput{CWD: "/srv/tool", MachineID: 8, AgentRepo: "notes"}, 4},
		{"a working directory named like a project without presence", SessionProjectInput{CWD: "/home/me/notes", MachineID: 8}, 5},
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
