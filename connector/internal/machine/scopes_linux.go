//go:build linux

package machine

// List the active transient scopes of a prefix (the relays of ZCode engines,
// `agora-zcode-*`), with what runs in them. A scope stays active as long as
// a single process lives in it: an orphan left by a session (a dev server)
// kept the unit name of a relay for days, without anyone seeing it.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ActiveScope: an active scope, since when, and its processes (pid +
// truncated command line, three at most).
type ActiveScope struct {
	Name    string
	Since   string
	Process []string
}

// ScopeNames (pure): the unit names of a `systemctl list-units --plain
// --no-legend` output (first column of each non-empty line).
func ScopeNames(output string) []string {
	var out []string
	for _, l := range strings.Split(output, "\n") {
		if f := strings.Fields(l); len(f) > 0 && strings.HasSuffix(f[0], ".scope") {
			out = append(out, f[0])
		}
	}
	return out
}

// ActiveScopes: the active scopes whose name starts with `prefixe`. Without
// user systemd (or in a trial): nothing. A failed read breaks nothing: the
// scope is listed without its details.
func ActiveScopes(prefix string) []ActiveScope {
	output, err := systemctl("list-units", "--type=scope", "--state=active", "--no-legend", "--plain",
		"--no-pager", prefix+"*")
	if err != nil {
		return nil
	}
	var out []ActiveScope
	for _, name := range ScopeNames(output) {
		s := ActiveScope{Name: strings.TrimSuffix(name, ".scope")}
		if det, err := systemctl("show", "-p", "ControlGroup", "-p", "ActiveEnterTimestamp", name); err == nil {
			cg := ""
			for _, l := range strings.Split(det, "\n") {
				switch {
				case strings.HasPrefix(l, "ControlGroup="):
					cg = strings.TrimPrefix(l, "ControlGroup=")
				case strings.HasPrefix(l, "ActiveEnterTimestamp="):
					s.Since = strings.TrimPrefix(l, "ActiveEnterTimestamp=")
				}
			}
			if cg != "" {
				s.Process = groupProcesses(filepath.Join("/sys/fs/cgroup", cg))
			}
		}
		out = append(out, s)
	}
	return out
}

func groupProcesses(dir string) []string {
	b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	var out []string
	for _, pid := range strings.Fields(string(b)) {
		cmd := pid
		if c, err := os.ReadFile(filepath.Join("/proc", pid, "cmdline")); err == nil {
			l := strings.TrimSpace(strings.ReplaceAll(string(c), "\x00", " "))
			if len(l) > 80 {
				l = l[:80] + "…"
			}
			cmd = fmt.Sprintf("%s (pid %s)", l, pid)
		}
		out = append(out, cmd)
		if len(out) == 3 {
			break
		}
	}
	return out
}
