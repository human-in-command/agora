package mcpconf

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// ToACP converts parsed project servers and resolved helper headers into the
// ACP 1.0 `mcpServers` slice accepted by `agy acp` `session/new` and
// `session/resume`. Returns a deterministic error if any server failed its
// headersHelper, uses an unsupported transport (`sse`), or carries a hardcoded
// secret in a stdio `env` block. Pure.
func ToACP(servers []Server, resolved map[string]map[string]string, failures map[string]string) ([]map[string]any, error) {
	if len(failures) > 0 {
		return nil, errors.New(FormatHelperFailures(failures))
	}
	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		switch s.Kind {
		case "http":
			var hdrs map[string]string
			if s.Helper != "" {
				var ok bool
				hdrs, ok = resolved[s.Name]
				if !ok || len(hdrs) == 0 {
					return nil, fmt.Errorf("headersHelper failed for MCP server %q (no headers)", s.Name)
				}
			} else {
				if err := SafeHeaders(s.Headers); err != nil {
					return nil, fmt.Errorf("MCP server %q has invalid headers (%w)", s.Name, err)
				}
				hdrs = s.Headers
			}
			out = append(out, map[string]any{
				"type":    "http",
				"name":    s.Name,
				"url":     s.URL,
				"headers": toNamedPairs(hdrs),
			})
		case "sse":
			return nil, fmt.Errorf("MCP server %q uses type %q, which is not supported by ACP (supported: http, stdio)", s.Name, s.Kind)
		case "stdio":
			if StdioHasSecret(s) {
				return nil, fmt.Errorf("MCP server %q defines a secret-looking env variable in .mcp.json: keep secrets in local user config, never in the repository", s.Name)
			}
			args := s.Args
			if args == nil {
				args = []string{}
			}
			out = append(out, map[string]any{
				"name":    s.Name,
				"command": s.Command,
				"args":    args,
				"env":     toNamedPairs(s.Env),
			})
		default:
			return nil, fmt.Errorf("MCP server %q uses unsupported type %q", s.Name, s.Kind)
		}
	}
	return out, nil
}

func toNamedPairs(m map[string]string) []map[string]string {
	if len(m) == 0 {
		return []map[string]string{}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]map[string]string, len(keys))
	for i, k := range keys {
		out[i] = map[string]string{"name": k, "value": m[k]}
	}
	return out
}

// TranslateCursor builds the `.cursor/mcp.json` document (carrying CursorMark)
// and the turn environment variables (`ODEA_MCP_<SERVER>_<HEADER>`). Resolved
// headers and literal secret headers never appear in the returned document.
// Pure.
func TranslateCursor(servers []Server, resolved map[string]map[string]string, failures map[string]string) (map[string]any, [][2]string, []string) {
	out := map[string]any{}
	var env [][2]string
	var notes []string
	taken := map[string]bool{}
	for _, s := range servers {
		if cause, ok := failures[s.Name]; ok {
			notes = append(notes, fmt.Sprintf("%s ignored: headersHelper failed (%s)", s.Name, cause))
			continue
		}
		switch s.Kind {
		case "http", "sse":
			m, note := cursorHTTPEntry(s, resolved, &env, taken)
			if note != "" {
				notes = append(notes, note)
				continue
			}
			out[s.Name] = m
		case "stdio":
			if StdioHasSecret(s) {
				notes = append(notes, s.Name+" omitted: secret env")
				continue
			}
			out[s.Name] = cursorStdioEntry(s)
		}
	}
	return map[string]any{CursorMarkKey: CursorMark, "mcpServers": out}, env, notes
}

// cursorHTTPEntry: the `.cursor/mcp.json` entry of an http or sse server; secret
// headers go to turn environment variables. A non-empty note means the server is
// ignored.
func cursorHTTPEntry(s Server, resolved map[string]map[string]string, env *[][2]string, taken map[string]bool) (map[string]any, string) {
	h := map[string]string{}
	if ents, ok := resolved[s.Name]; ok {
		placeHeaders(s.Name, ents, h, env, taken)
	} else if s.Helper != "" {
		return nil, s.Name + " ignored: headersHelper failed (no headers)"
	} else {
		literals := map[string]string{}
		for k, v := range s.Headers {
			if SecretName(k) {
				placeHeaders(s.Name, map[string]string{k: v}, h, env, taken)
			} else {
				literals[k] = v
			}
		}
		for k, v := range literals {
			h[k] = v
		}
	}
	m := map[string]any{"type": s.Kind, "url": s.URL}
	if len(h) > 0 {
		m["headers"] = h
	}
	return m, ""
}

// cursorStdioEntry: the `.cursor/mcp.json` entry of a stdio server.
func cursorStdioEntry(s Server) map[string]any {
	m := map[string]any{"type": "stdio", "command": s.Command}
	if len(s.Args) > 0 {
		m["args"] = s.Args
	}
	if len(s.Env) > 0 {
		m["env"] = s.Env
	}
	if s.Cwd != "" {
		m["cwd"] = s.Cwd
	}
	return m
}

func placeHeaders(server string, ents, dest map[string]string, env *[][2]string, taken map[string]bool) {
	keys := make([]string, 0, len(ents))
	for k := range ents {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		name := freeName(VariableName(server, k), taken)
		dest[k] = "${env:" + name + "}"
		*env = append(*env, [2]string{name, ents[k]})
	}
}

// VariableName returns the environment variable name carrying a secret header.
func VariableName(server, header string) string {
	return "ODEA_MCP_" + segment(server) + "_" + segment(header)
}

func segment(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
			gap = false
			continue
		}
		if !gap && b.Len() > 0 {
			b.WriteByte('_')
			gap = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "X"
	}
	return out
}

func freeName(base string, taken map[string]bool) string {
	n := base
	for i := 2; taken[n]; i++ {
		n = fmt.Sprintf("%s_%d", base, i)
	}
	taken[n] = true
	return n
}

// StdioHasSecret reports whether a stdio server declares an env variable whose
// name looks like a credential/secret.
func StdioHasSecret(s Server) bool {
	for k := range s.Env {
		if SecretName(k) {
			return true
		}
	}
	return false
}

// SecretName reports whether an env variable or HTTP header name suggests a
// secret value that must never be written into a generated config file.
func SecretName(name string) bool {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
			b.WriteByte(' ')
		}
	}
	for _, word := range strings.Fields(b.String()) {
		switch word {
		case "AUTHORIZATION", "CREDENTIAL", "CREDENTIALS", "KEY", "PASSPHRASE", "PASSWORD", "SECRET", "TOKEN":
			return true
		}
	}
	return false
}
