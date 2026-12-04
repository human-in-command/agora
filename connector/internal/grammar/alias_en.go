package grammar

// EnglishAliases: the English synonyms accepted besides the canonical names of
// `connector/grammaire.json`.
var EnglishAliases = map[string]string{
	"send":         "write",
	"me":           "whoami",
	"stop":         "terminate",
	"alarm":        "wake",
	"remind":       "wake",
	"docs":         "documents",
	"upload":       "deposit",
	"repos":        "projects",
	"repositories": "projects",
}

// FormerNames: the names a command had before it was renamed. A call that still
// uses one is answered like the current name, so nothing breaks while the guides
// and the habits catch up.
var FormerNames = map[string]string{
	"depots": "projects",
}

// ResolveName returns the canonical name of a command of the embedded grammar
// (or `name` as is).
func ResolveName(name string) string {
	g, err := Embedded()
	if err != nil {
		return name
	}
	return g.Resolve(name)
}
