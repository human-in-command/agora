package machine

// What repository discovery has in common between Unix (discovery.go) and
// Windows (discovery_windows_pure.go): reading the configuration values, the
// Python way, and naming repositories.

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
)

// iterate: `[str(x) for x in v]` (a list, or the characters of a text).
func iterate(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = pyjson.Str(e)
		}
		return out
	case string:
		out := []string{}
		for _, r := range x {
			out = append(out, string(r))
		}
		return out
	case *pyjson.Object:
		return x.Keys()
	}
	return nil
}

// pyInt follows `int(v)`: integer, truncated float, integer text, boolean.
func pyInt(v any) (int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		if n, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return int(n), true
		}
		if f, err := x.Float64(); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			return int(f), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(strings.ReplaceAll(x, "_", ""))); err == nil {
			return n, true
		}
	}
	return 0, false
}

// pyFloat follows `float(v)`.
func pyFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

var reUnclean = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func cleanName(name string) string {
	n := strings.Trim(reUnclean.ReplaceAllString(name, "-"), "-.")
	if len(n) > 90 {
		n = n[:90] // ASCII only after the replacement
	}
	if n != "" && isASCIIAlnum(n[0]) {
		return n
	}
	if n != "" {
		return "d-" + n
	}
	return "depot"
}

func isASCIIAlnum(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// Name follows `nommer`: paths → unique names; the folder name, then
// `parent-name`, then `-2`, `-3`… The names in `pris` are never reassigned.
func Name(paths []string, taken map[string]bool) []Pair {
	return nameWith(paths, taken, Base, Dir)
}

// nameWith: Name, with paths cut by `baseOf` and `dirOf` (those of
// Windows, tested everywhere).
func nameWith(paths []string, taken map[string]bool, baseOf, dirOf func(string) string) []Pair {
	var out []Pair
	dans := map[string]bool{}
	for _, c := range paths {
		b := baseOf(c)
		if b == "" {
			b = "racine"
		}
		base := cleanName(b)
		name := base
		if taken[name] || dans[name] {
			name = cleanName(baseOf(dirOf(c)) + "-" + base)
		}
		for i := 2; taken[name] || dans[name]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		dans[name] = true
		out = append(out, Pair{name, c})
	}
	return out
}
