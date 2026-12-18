package mcpconf

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// CheckGlobalJSONFile audits a tool's global JSON configuration file against
// `allowed` (`allowed_global_mcps`). When `allowed` is nil (option absent),
// auditing is disabled and nil is returned without reading the file. When
// `allowed` is non-nil (including an empty slice `[]string{}`), only server
// names are inspected (values are never read or returned): missing file returns
// nil, while an unreadable file or any active (non-disabled) server outside
// `allowed` returns a deterministic error naming the server(s) and file path.
func CheckGlobalJSONFile(path string, allowed []string, keyPath ...string) error {
	if allowed == nil || path == "" || len(keyPath) == 0 {
		return nil
	}
	names, err := ReadGlobalJSONServerNames(path, keyPath...)
	if err != nil {
		return err
	}
	return CheckGlobalServers(path, names, allowed)
}

// ReadGlobalJSONServerNames returns the sorted names of active (non-disabled)
// MCP servers under keyPath in a JSON file. Missing file → (nil, nil).
func ReadGlobalJSONServerNames(path string, keyPath ...string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot read global MCP config %s", path)
	}
	if len(b) > MaxFileSize {
		return nil, fmt.Errorf("global MCP config %s exceeds %d bytes", path, MaxFileSize)
	}
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil || doc == nil {
		return nil, fmt.Errorf("global MCP config %s is not valid JSON", path)
	}
	cur := doc
	for i, k := range keyPath {
		next, ok := cur[k]
		if !ok || next == nil {
			return nil, nil
		}
		m, ok := next.(map[string]any)
		if !ok {
			if i == len(keyPath)-1 {
				return nil, fmt.Errorf("global MCP config %s has non-object %q", path, strings.Join(keyPath, "."))
			}
			return nil, nil
		}
		cur = m
	}
	var names []string
	for name, val := range cur {
		if m, ok := val.(map[string]any); ok {
			if disabled, ok := m["disabled"].(bool); ok && disabled {
				continue
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

// CheckGlobalServers verifies that every server in activeNames is listed in
// allowed. When allowed is nil (option absent), auditing is disabled and nil
// is returned. When allowed is non-nil (even empty), every active server not
// in allowed is refused. Pure.
func CheckGlobalServers(path string, activeNames, allowed []string) error {
	if allowed == nil || len(activeNames) == 0 {
		return nil
	}
	allow := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		if s := strings.TrimSpace(a); s != "" {
			allow[s] = true
		}
	}
	var unauthorized []string
	for _, name := range activeNames {
		if !allow[name] {
			unauthorized = append(unauthorized, name)
		}
	}
	if len(unauthorized) == 0 {
		return nil
	}
	slices.Sort(unauthorized)
	if len(unauthorized) == 1 {
		return fmt.Errorf("global MCP server %q in %s is not in allowed_global_mcps: remove it from %s or allow it in the connector config",
			unauthorized[0], path, path)
	}
	return fmt.Errorf("global MCP servers [%s] in %s are not in allowed_global_mcps: remove them from %s or allow them in the connector config",
		strings.Join(unauthorized, ", "), path, path)
}
