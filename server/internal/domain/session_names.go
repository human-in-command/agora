package domain

import "regexp"

var sessionRef = regexp.MustCompile(`^[^\s#"]+@[^\s#"]+#([a-z0-9]{5})$`)

// sessionFields are the fields of a system line that designate a session. Any
// other field is free text (a reason, a title) and is never read nor changed.
var sessionFields = map[string]bool{
	"qui": true, "who": true, "session": true, "invite": true, "invited": true,
	"releve": true, "successor": true, "ancienne": true, "predecessor": true,
	"requester": true, "requester_handle": true, "retire": true, "par_qui": true, "avec": true,
}

// SessionRefsIn returns, by reference handle#code, the code of every session
// the data of a system line designates.
func SessionRefsIn(data map[string]any) map[string]string {
	refs := map[string]string{}
	mapSessionRefs(data, func(ref, code string) string {
		refs[ref] = code
		return ref
	})
	return refs
}

// NameSessions returns the data of a system line where a session designated
// by its reference handle#code carries its name instead of its code. names is
// keyed by reference; a session absent from it keeps its code.
func NameSessions(data map[string]any, names map[string]string) map[string]any {
	return mapSessionRefs(data, func(ref, code string) string {
		if name := names[ref]; name != "" {
			return ref[:len(ref)-len(code)] + name
		}
		return ref
	})
}

func mapSessionRefs(data map[string]any, replace func(ref, code string) string) map[string]any {
	var value func(v any) any
	value = func(v any) any {
		switch t := v.(type) {
		case string:
			if m := sessionRef.FindStringSubmatch(t); m != nil {
				return replace(t, m[1])
			}
		case []any:
			out := make([]any, len(t))
			for i, e := range t {
				out[i] = value(e)
			}
			return out
		}
		return v
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		if sessionFields[k] {
			v = value(v)
		}
		out[k] = v
	}
	return out
}
