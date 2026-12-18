package httpapi

import (
	"strconv"
	"strings"
)

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func cleanQuoted(s string) string {
	s = strings.TrimSpace(s)
	if unq, err := strconv.Unquote(`"` + s + `"`); err == nil {
		return unq
	}
	return strings.ReplaceAll(s, `\"`, `"`)
}

func cleanActor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "operator ")
	s = strings.TrimPrefix(s, "l'opérateur ")
	s = strings.TrimSuffix(s, ".")
	return strings.TrimSpace(s)
}

func nonEmptyString(d eventData, key string) bool {
	v, ok := d[key]
	if !ok || v == nil {
		return false
	}
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func copyAliasString(d eventData, dst string, aliases ...string) {
	if nonEmptyString(d, dst) {
		return
	}
	for _, src := range aliases {
		if v, ok := d[src]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				d[dst] = strings.TrimSpace(s)
				return
			}
		}
	}
}

func copyAliasAny(d eventData, dst string, aliases ...string) {
	if v, ok := d[dst]; ok && v != nil {
		return
	}
	for _, src := range aliases {
		if v, ok := d[src]; ok && v != nil {
			d[dst] = v
			return
		}
	}
}

func setIfEmptyString(d eventData, key, val string) {
	if nonEmptyString(d, key) || strings.TrimSpace(val) == "" {
		return
	}
	d[key] = strings.TrimSpace(val)
}

func splitCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
