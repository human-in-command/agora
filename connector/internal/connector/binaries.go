package connector

// The tools by their path. The machine's service runs with a reduced PATH
// (`~/.local/bin:/usr/local/bin:/usr/bin:/bin`): a Claude installed by nvm,
// found in the terminal, stays invisible to it (in a beta test:
// `host.session.spawn = non`, "binaire claude introuvable", without
// warning). So the installer writes the detected path in
// `tools.<outil>.binary` of `~/.agora/config.json`; and at startup, if
// this path has disappeared (it contains the node version: an `nvm install`
// makes it wrong without a message), or if nothing is configured and the
// service's PATH does not find it, the connector looks for it at the known
// locations and rewrites it.

import (
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// ExecutableTool: a tool and the name of its executable.
type ExecutableTool struct {
	Tool, Executable string
}

// Executables: the registered tools that say the name of their executable
// (contract.ExecutableName).
func Executables(tools []contract.Tool) []ExecutableTool {
	var out []ExecutableTool
	for _, o := range tools {
		if e, ok := o.(contract.ExecutableName); ok {
			out = append(out, ExecutableTool{Tool: o.Name(), Executable: e.ExecutableName()})
		}
	}
	return out
}

// samePath: two spellings of a same path (filepath.Clean; on Windows,
// case-insensitive and `/` like `\`).
func samePath(a, b, goos string) bool {
	if a == "" || b == "" {
		return false
	}
	if goos == "windows" {
		n := func(s string) string { return path.Clean(strings.ReplaceAll(s, `\`, "/")) }
		return strings.EqualFold(n(a), n(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func toolSection(conf *pyjson.Object, tool string, create bool) *pyjson.Object {
	o := pyjson.Obj(conf.Get("outils"))
	if o == nil {
		if !create {
			return nil
		}
		o = pyjson.New()
		conf.Set("outils", o)
	}
	s := pyjson.Obj(o.Get(tool))
	if s == nil && create {
		s = pyjson.New()
		o.Set(tool, s)
	}
	return s
}

// ConfiguredBinary: `tools.<outil>.binary` ("": none).
func ConfiguredBinary(conf *pyjson.Object, tool string) string {
	if s := toolSection(conf, tool, false); s != nil {
		if v := s.Get("binaire"); pyjson.Truthy(v) {
			return pyjson.Str(v)
		}
	}
	return ""
}

// SetBinaries: the installer writes the detected path of each tool
// (absolute), unless a configured binary already exists. Returns true if the
// configuration changed.
func SetBinaries(conf *pyjson.Object, paths map[string]string) bool {
	change := false
	var names []string
	for n := range paths {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := paths[n]
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		if c := ConfiguredBinary(conf, n); c != "" && (samePath(c, p, runtime.GOOS) || machine.IsExecutable(machine.Expand(c), runtime.GOOS)) {
			continue
		}
		toolSection(conf, n, true).Set("binaire", p)
		change = true
	}
	return change
}

// RepairBinaries: at the connector's startup. `chemin(exe)`: the lookup in
// the service's PATH. Returns one log line per deviation, and true if the
// configuration changed (to be rewritten).
func RepairBinaries(conf *pyjson.Object, tools []ExecutableTool, home string, path func(exe string) string) ([]string, bool) {
	return reparerBinaires(conf, tools, home, path, runtime.GOOS)
}

func reparerBinaires(conf *pyjson.Object, tools []ExecutableTool, home string, path func(exe string) string, goos string) ([]string, bool) {
	var lines []string
	change := false
	for _, o := range tools {
		configured := ConfiguredBinary(conf, o.Tool)
		if configured != "" {
			if machine.IsExecutable(machine.Expand(configured), goos) || samePath(path(o.Executable), machine.Expand(configured), goos) {
				continue // present, or the PATH finds it where it is configured
			}
			if p := machine.KnownExecutable(home, o.Executable, goos); p != "" {
				toolSection(conf, o.Tool, true).Set("binaire", p)
				change = true
				lines = append(lines, fmt.Sprintf("%s: configured binary %s missing, found at %s (config.json updated)", o.Tool, configured, p))
			} else if p := path(o.Executable); p != "" {
				toolSection(conf, o.Tool, true).Set("binaire", p)
				change = true
				lines = append(lines, fmt.Sprintf("%s: configured binary %s missing, found in PATH at %s (config.json updated)", o.Tool, configured, p))
			} else {
				lines = append(lines, fmt.Sprintf("%s: configured binary %s missing, not found elsewhere (tools.%s.binary in ~/.agora/config.json, or agora install --review)", o.Tool, configured, o.Tool))
			}
			continue
		}
		if path(o.Executable) != "" {
			continue
		}
		if p := machine.KnownExecutable(home, o.Executable, goos); p != "" {
			toolSection(conf, o.Tool, true).Set("binaire", p)
			change = true
			lines = append(lines, fmt.Sprintf("%s: outside service PATH, found at %s (written to config.json, tools.%s.binary)", o.Tool, p, o.Tool))
		}
	}
	return lines, change
}
