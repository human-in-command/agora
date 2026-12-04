package machine

import (
	"sort"
	"strings"
)

// EnvBuilder builds an ordered, deduplicated environment (the last setting
// of a key wins, the order is that of its first appearance) — the core of
// `LaunchEnv`, which was copied identically in `tools/claude` and
// `tools/zcode` (the connector's filtering, the sorted addition of the
// configuration, the role), each adding its own variables afterwards (ZCode:
// mailbox, CLI in Node mode).
type EnvBuilder struct {
	order  []string
	values map[string]string
}

// NewEnvBuilder: empty.
func NewEnvBuilder() *EnvBuilder { return &EnvBuilder{values: map[string]string{}} }

// Set: a variable (replaces its value if already set, without moving its
// place).
func (b *EnvBuilder) Set(k, v string) {
	if _, ok := b.values[k]; !ok {
		b.order = append(b.order, k)
	}
	b.values[k] = v
}

// Filter: the variables of `base` (`os.Environ()` form) whose name starts
// with no prefix of `exclus`.
func (b *EnvBuilder) Filter(base, excludedList []string) {
	for _, kv := range base {
		k, v, _ := strings.Cut(kv, "=")
		discarded := false
		for _, p := range excludedList {
			if strings.HasPrefix(k, p) {
				discarded = true
				break
			}
		}
		if !discarded {
			b.Set(k, v)
		}
	}
}

// Env: the list of `k=v`, in setting order.
func (b *EnvBuilder) Env() []string {
	out := make([]string, len(b.order))
	for i, k := range b.order {
		out[i] = k + "=" + b.values[k]
	}
	return out
}

// LaunchEnv follows `env_lancement`: the connector's environment without
// what belongs to another session (`exclus`, the prefixes specific to the
// calling tool), plus the machine's configuration (`extra`, sorted), plus
// the role, plus the tool's own variables (`supplements`, set last, in the
// given order).
func LaunchEnv(base, excludedList []string, extra map[string]string, role string, extras ...[2]string) []string {
	b := NewEnvBuilder()
	b.Filter(base, excludedList)
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.Set(k, extra[k])
	}
	if role != "" {
		b.Set("AGORA_ROLE", role)
	}
	for _, s := range extras {
		b.Set(s[0], s[1])
	}
	return b.Env()
}
