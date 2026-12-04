package machine

import "testing"

// Outside a repository, the session is declared with the repository `aucun`
// (like AGORA_REPO=aucun), never "nothing" again.
func TestEffectiveRepositoryNoneByDefault(t *testing.T) {
	outsideRepo := func(string) string { return "" }
	dansDepot := func(string) string { return "/home/x/sentinel-control" }
	for _, c := range []struct {
		repo   string
		root   func(string) string
		wanted string
	}{
		{"", outsideRepo, NoRepository},
		{"  ", outsideRepo, NoRepository},
		{"", dansDepot, "sentinel-control"},
		{"autre", dansDepot, "autre"},
		{"aucun", dansDepot, "aucun"},
	} {
		if got := EffectiveRepository("/d", c.repo, c.root); got != c.wanted {
			t.Errorf("DepotEffectif(%q) = %q, voulu %q", c.repo, got, c.wanted)
		}
	}
	if NoRepository != "aucun" {
		t.Fatal("la valeur de AGORA_REPO pour une session sans dépôt est `aucun`")
	}
}
