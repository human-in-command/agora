package machine

import "testing"

// Outside any project, no repository name is invented: the session is not
// declared (never declared as "no repository").
func TestEffectiveRepositoryEmptyOutsideAnyProject(t *testing.T) {
	outside := func(string) string { return "" }
	inside := func(string) string { return "/home/x/demo-ops" }
	for _, c := range []struct {
		repo   string
		root   func(string) string
		wanted string
	}{
		{"", outside, ""},
		{"  ", outside, ""},
		{"", inside, "demo-ops"},
		{"other", inside, "other"},
		{"aucun", inside, "aucun"},
	} {
		if got := EffectiveRepository("/d", c.repo, c.root); got != c.wanted {
			t.Errorf("EffectiveRepository(%q) = %q, want %q", c.repo, got, c.wanted)
		}
	}
}
