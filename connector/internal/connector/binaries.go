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
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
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

// On Windows, os.Stat sets no execution bit — each startup said the
// configured binary "disparu" and "found it again" at the same path. A
// regular file is enough there.
func executableFor(mode os.FileMode, goos string) bool {
	return mode.IsRegular() && (goos == "windows" || mode&0o111 != 0)
}

func isExecutable(p, goos string) bool {
	st, err := os.Stat(p)
	return err == nil && executableFor(st.Mode(), goos)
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

// nodeVersion: `v22.14.0` → [22 14 0] (unreadable: empty).
func nodeVersion(name string) []int {
	var out []int
	for _, x := range strings.Split(strings.TrimPrefix(name, "v"), ".") {
		n, err := strconv.Atoi(x)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func newer(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return len(a) > len(b)
}

// KnownPaths: where a tool gets installed outside the service's PATH, in
// order of preference (nvm: the most recent node version first).
func KnownPaths(home, exe string) []string {
	out := []string{
		filepath.Join(home, ".local", "bin", exe),
		filepath.Join(home, ".claude", "local", exe),
	}
	nvm, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", exe))
	sort.SliceStable(nvm, func(i, j int) bool {
		vi := nodeVersion(filepath.Base(filepath.Dir(filepath.Dir(nvm[i]))))
		vj := nodeVersion(filepath.Base(filepath.Dir(filepath.Dir(nvm[j]))))
		return newer(vi, vj)
	})
	out = append(out, nvm...)
	for _, d := range []string{".npm-global/bin", ".bun/bin", ".volta/bin", ".yarn/bin"} {
		out = append(out, filepath.Join(home, d, exe))
	}
	return append(out, "/usr/local/bin/"+exe, "/opt/homebrew/bin/"+exe)
}

func findKnown(home, exe, goos string) string {
	for _, p := range KnownPaths(home, exe) {
		if isExecutable(p, goos) {
			return p
		}
	}
	return ""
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
		if c := ConfiguredBinary(conf, n); c != "" && (samePath(c, p, runtime.GOOS) || isExecutable(machine.Expand(c), runtime.GOOS)) {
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
			if isExecutable(machine.Expand(configured), goos) || samePath(path(o.Executable), machine.Expand(configured), goos) {
				continue // present, or the PATH finds it where it is configured
			}
			if p := findKnown(home, o.Executable, goos); p != "" {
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
		if p := findKnown(home, o.Executable, goos); p != "" {
			toolSection(conf, o.Tool, true).Set("binaire", p)
			change = true
			lines = append(lines, fmt.Sprintf("%s: outside service PATH, found at %s (written to config.json, tools.%s.binary)", o.Tool, p, o.Tool))
		}
	}
	return lines, change
}
