//go:build linux

package machine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeSystemdRun: a fake systemd-run binary that the real probeScope
// executes. It appends the XDG_RUNTIME_DIR it receives to `record` (one line
// per execution) and exits with the code read from `state`.
func fakeSystemdRun(t *testing.T) (bin, record, state string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "systemd-run")
	record = filepath.Join(dir, "record")
	state = filepath.Join(dir, "state")
	script := "#!/bin/sh\necho \"XDG_RUNTIME_DIR=$XDG_RUNTIME_DIR\" >> \"" + record + "\"\nexit $(cat \"" + state + "\")\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	return bin, record, state
}

// trialScope: no XDG_RUNTIME_DIR in the connector's environment, a user
// runtime dir that exists, the fake systemd-run binary and `env` found.
// The probe is NOT replaced: the real probeScope runs the fake binary.
func trialScope(t *testing.T) (bin, record, state, run string) {
	t.Helper()
	bin, record, state = fakeSystemdRun(t)
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("ODEA_SANS_SYSTEMCTL", "")
	origLookPath, origIsDir := lookPathFunc, isDirFunc
	t.Cleanup(func() { lookPathFunc, isDirFunc = origLookPath, origIsDir })
	lookPathFunc = func(name string) (string, error) {
		switch name {
		case "systemd-run":
			return bin, nil
		case "env":
			return "/usr/bin/env", nil
		case "vibe":
			return "/usr/bin/vibe", nil
		}
		return "", fmt.Errorf("not found: %s", name)
	}
	isDirFunc = func(string) bool { return true }
	run = fmt.Sprintf("/run/user/%d", os.Getuid())
	return bin, record, state, run
}

// probeCount: how many times the fake systemd-run was executed (the probe).
func probeCount(t *testing.T, record string) int {
	t.Helper()
	b, err := os.ReadFile(record)
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

// lastProbeXdg: the XDG_RUNTIME_DIR of the last probe execution ("" if none).
func lastProbeXdg(t *testing.T, record string) string {
	t.Helper()
	b, err := os.ReadFile(record)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := lines[len(lines)-1]
	return strings.TrimPrefix(last, "XDG_RUNTIME_DIR=")
}

// #1069: the probe and the launch receive the same XDG_RUNTIME_DIR value.
func TestOutsideServiceSameXdgRuntimeDirAsProbe(t *testing.T) {
	bin, record, _, run := trialScope(t)
	tool := []string{"vibe", "--prompt"}

	// Without XDG_RUNTIME_DIR: the wrapped command carries the addition
	// (env prefix — env execs, same PID), and the probe received the same
	// value through its environment (userSystemdEnv).
	got := OutsideService(tool, "odea-vibe-test-a")
	want := []string{"/usr/bin/env", "XDG_RUNTIME_DIR=" + run, bin, "--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-a", "--description=odea-vibe-test-a", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch without XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}
	if xdg := lastProbeXdg(t, record); xdg != run {
		t.Errorf("probe received XDG_RUNTIME_DIR=%q, launch carries %q", xdg, run)
	}

	// With XDG_RUNTIME_DIR set: no addition on either side — the probe
	// inherits it, the launch carries no prefix.
	t.Setenv("XDG_RUNTIME_DIR", "/custom/run")
	got = OutsideService(tool, "odea-vibe-test-b")
	want = []string{bin, "--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-b", "--description=odea-vibe-test-b", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch with XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}
	if xdg := lastProbeXdg(t, record); xdg != "/custom/run" {
		t.Errorf("probe received XDG_RUNTIME_DIR=%q, want /custom/run", xdg)
	}
}

// The env binary is looked up before the probe: when the addition cannot be
// carried, the command goes as is and the probe is not run for nothing.
func TestOutsideServiceEnvLookupBeforeProbe(t *testing.T) {
	bin, record, _, _ := trialScope(t)
	lookPathFunc = func(name string) (string, error) {
		switch name {
		case "systemd-run":
			return bin, nil
		case "vibe":
			return "/usr/bin/vibe", nil
		}
		return "", fmt.Errorf("not found: %s", name) // no "env"
	}
	tool := []string{"vibe", "--prompt"}
	if got := OutsideService(tool, "odea-vibe-test-c"); !reflect.DeepEqual(got, tool) {
		t.Errorf("no env binary: got %q, want the command as is %q", got, tool)
	}
	if n := probeCount(t, record); n != 0 {
		t.Errorf("probe ran %d times although the addition cannot be carried", n)
	}
}

// #1069: a systemd-run that fails after a successful probe. The fake binary
// succeeds for the first probe, then fails: the next launch re-probes (the
// real probeScope runs the fake again) and the command goes as is — a
// systemd-run failure is never read as the tool's error.
func TestOutsideServiceReprobesBeforeEveryLaunch(t *testing.T) {
	_, record, state, _ := trialScope(t)
	tool := []string{"vibe", "--prompt"}

	// Launch 1: the probe succeeds → wrapped.
	if got := OutsideService(tool, "odea-vibe-test-1"); len(got) == len(tool) {
		t.Errorf("probe succeeded: want the wrapped command, got %q", got)
	}
	if n := probeCount(t, record); n != 1 {
		t.Fatalf("probe calls: %d, want 1", n)
	}

	// systemd-run fails after the successful probe: the next launch
	// re-probes and goes as is.
	if err := os.WriteFile(state, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := OutsideService(tool, "odea-vibe-test-2"); !reflect.DeepEqual(got, tool) {
		t.Errorf("failing systemd-run: got %q, want the command as is %q", got, tool)
	}
	if n := probeCount(t, record); n != 2 {
		t.Errorf("probe calls: %d, want 2 (replayed before the next launch)", n)
	}

	// The probe is replayed again before the following launch.
	if err := os.WriteFile(state, []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := OutsideService(tool, "odea-vibe-test-3"); len(got) == len(tool) {
		t.Errorf("probe succeeded again: want the wrapped command, got %q", got)
	}
	if n := probeCount(t, record); n != 3 {
		t.Errorf("probe calls: %d, want 3", n)
	}
}

// prefixEnv: the addition travels in the command line; env execs the
// command (same PID, same outputs) and the input slice is not mutated.
func TestPrefixEnv(t *testing.T) {
	argv := []string{"/usr/bin/systemd-run", "--user", "--scope", "--", "vibe", "--prompt"}
	got := prefixEnv("/usr/bin/env", argv, "/run/user/1000")
	want := []string{"/usr/bin/env", "XDG_RUNTIME_DIR=/run/user/1000", "/usr/bin/systemd-run",
		"--user", "--scope", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if argv[0] != "/usr/bin/systemd-run" || len(argv) != 6 {
		t.Errorf("input slice mutated: %q", argv)
	}
}
