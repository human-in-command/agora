package domain

import "regexp"

var (
	sessionRefIn    = regexp.MustCompile(`@[^\s#"]+#([a-z0-9]{5})\b`)
	sessionRefWhole = regexp.MustCompile(`^([^\s#"]+@[^\s#"]+)#([a-z0-9]{5})$`)
)

// SessionCodesIn returns the codes of the sessions cited as handle#code in texts.
func SessionCodesIn(texts ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range texts {
		for _, m := range sessionRefIn.FindAllStringSubmatch(t, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	return out
}

// NameSessions returns the data of a system line where every value that is a
// session reference handle#code carries the name of the session instead of its
// code. A session without a name keeps its code.
func NameSessions(v any, names map[string]string) any {
	switch t := v.(type) {
	case string:
		if m := sessionRefWhole.FindStringSubmatch(t); m != nil && names[m[2]] != "" {
			return m[1] + "#" + names[m[2]]
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = NameSessions(e, names)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = NameSessions(e, names)
		}
		return out
	}
	return v
}
