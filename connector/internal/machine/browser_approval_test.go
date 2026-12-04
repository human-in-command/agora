package machine

import "testing"

// The browser judges a folder like the server (`depot_a_approuver`).
// `approuve` takes up the rule of `connector.RepositoryApproved`: the checkbox
// is authoritative, otherwise the trusted root. Pure: no disk.
func TestBrowserApproved(t *testing.T) {
	cases := map[string]string{
		"/h/a":          "confirme",
		"/h/non":        "exclu",
		"/x/oui":        "confirme",
		"/h/a/sous":     "exclu",
		`c:\src\w`:      "confirme",
		`c:\src\w\sous`: "exclu",
		`d:\work\repo`:  "confirme",
	}
	trust := []string{"/h", `C:\Sources`}
	approved := func(path string) bool {
		k := RepositoryKey(path)
		if k == "" {
			return false
		}
		switch cases[k] {
		case "confirme":
			return true
		case "exclu":
			return false
		}
		_, ok := UnderRepositoryRoot(path, trust)
		return ok
	}
	declared := []string{"/h/a", "/h/non", "/x/oui", "/x/autre", "/h/a/sous",
		`C:\Src\W`, `C:\Src\W\Sous`, `D:\Work\Repo`}

	// The path of the subfolder is not itself ticked: that is the default.
	if approved("/x/oui/src") {
		t.Fatal("le sous-dossier n'est pas approuvé par son propre chemin")
	}
	if !approved("/h/non/src") {
		t.Fatal("sans le dépôt contenant, la racine de confiance approuverait le sous-dossier")
	}

	for path, expected := range map[string]bool{
		"/h/a/src":         true,  // subfolder of an approved repository
		"/x/oui/src":       true,  // ticked repository, root without trust for new ones
		"/x/autre/src":     false, // declared repository not approved
		"/h/non/src":       false, // unticked repository, the trusted root does not prevail
		"/h/neuf":          true,  // outside a declared repository: the trusted root decides
		"/x/neuf":          false, // outside a declared repository, root without the option
		"/x/ouiplus/src":   false, // by components: /x/oui does not contain /x/ouiplus
		"/h/a/autre":       true,  // the deepest repository is /h/a, approved
		"/h/a/sous/x":      false, // the deepest is /h/a/sous, unticked
		`C:\Src\W\bidule`:  true,  // Windows, approved repository
		`c:/src/w/autre`:   true,  // case and slashes: the W repository
		`c:/src/w/SOUS/x`:  false, // case: the deepest is Sous, unticked
		`d:\work\repo\src`: true,  // drive letter, ticked box, no trusted root
		`D:\Ailleurs\src`:  false,
		"/x/oui":           true, // the repository itself
	} {
		if g := BrowserApproved(path, declared, approved); g != expected {
			t.Errorf("ApprouveNavigateur(%q) = %v, attendu %v", path, g, expected)
		}
	}
	if BrowserApproved("/x/oui/src", declared, nil) {
		t.Error("sans juge : rien n'est approuvé")
	}
	if BrowserApproved("/h/neuf", nil, approved) != approved("/h/neuf") {
		t.Error("aucun dépôt déclaré : le juge tranche sur le chemin")
	}
}
