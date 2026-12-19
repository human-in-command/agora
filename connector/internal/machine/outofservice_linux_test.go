//go:build linux

package machine

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

// trials: binaries found, a user runtime dir that exists, no XDG_RUNTIME_DIR
// in the connector's environment, and a probe the test drives.
func trialScope(t *testing.T, answers []bool) (probes *int, run string) {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("ODEA_SANS_SYSTEMCTL", "")
	origLookPath, origIsDir, origProbe := lookPathFunc, isDirFunc, probeScope
	t.Cleanup(func() { lookPathFunc, isDirFunc, probeScope = origLookPath, origIsDir, origProbe })
	lookPathFunc = func(name string) (string, error) {
		switch name {
		case "systemd-run":
			return "/usr/bin/systemd-run", nil
		case "env":
			return "/usr/bin/env", nil
		case "vibe":
			return "/usr/bin/vibe", nil
		}
		return "", fmt.Errorf("not found: %s", name)
	}
	isDirFunc = func(string) bool { return true }
	n := 0
	probeScope = func(string) bool {
		a := answers[n]
		n++
		return a
	}
	return &n, fmt.Sprintf("/run/user/%d", os.Getuid())
}

// #1069: a launch without XDG_RUNTIME_DIR carries the same addition as the
// probe, so the probe can no longer succeed where the launch fails.
func TestOutsideServiceCarriesProbeEnvironment(t *testing.T) {
	probes, run := trialScope(t, []bool{true, true, true})
	tool := []string{"vibe", "--prompt"}

	// Without XDG_RUNTIME_DIR: the wrapped command is prefixed by
	// `env XDG_RUNTIME_DIR=...` — env execs, same PID — like the probe's
	// environment (userSystemdEnv adds the same value).
	got := OutsideService(tool, "odea-vibe-test-a")
	want := []string{"/usr/bin/env", "XDG_RUNTIME_DIR=" + run, "/usr/bin/systemd-run",
		"--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-a", "--description=odea-vibe-test-a", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch without XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}

	// With XDG_RUNTIME_DIR set: no addition, the probe adds none either.
	t.Setenv("XDG_RUNTIME_DIR", "/custom/run")
	got = OutsideService(tool, "odea-vibe-test-b")
	want = []string{"/usr/bin/systemd-run", "--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-b", "--description=odea-vibe-test-b", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch with XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}

	// The addition cannot be carried (no env binary): as is, rather than
	// wrapped in other conditions than the probe's.
	t.Setenv("XDG_RUNTIME_DIR", "")
	lookPathFunc = func(name string) (string, error) {
		if name == "env" {
			return "", fmt.Errorf("not found: env")
		}
		return "/usr/bin/" + name, nil
	}
	if got = OutsideService(tool, "odea-vibe-test-c"); !reflect.DeepEqual(got, tool) {
		t.Errorf("no env binary: got %q, want the command as is %q", got, tool)
	}
	if *probes != 3 {
		t.Errorf("probe calls: %d, want 3 (one per launch)", *probes)
	}
}

// #1069: a systemd-run that fails after a successful probe. The probe is
// replayed before every launch: the failing launch goes as is — its
// systemd-run failure is never read as the tool's error — and the next
// launch probes again.
func TestOutsideServiceReprobesBeforeEveryLaunch(t *testing.T) {
	probes, _ := trialScope(t, []bool{true, false, true})
	tool := []string{"vibe", "--prompt"}

	if got := OutsideService(tool, "odea-vibe-test-1"); len(got) == len(tool) {
		t.Errorf("probe succeeded: want the wrapped command, got %q", got)
	}
	if *probes != 1 {
		t.Fatalf("probe calls: %d, want 1", *probes)
	}

	// systemd-run fails after the successful probe: as is.
	if got := OutsideService(tool, "odea-vibe-test-2"); !reflect.DeepEqual(got, tool) {
		t.Errorf("failing systemd-run: got %q, want the command as is %q", got, tool)
	}
	if *probes != 2 {
		t.Errorf("probe calls: %d, want 2 (replayed before the next launch)", *probes)
	}

	// The probe is replayed again before the following launch.
	if got := OutsideService(tool, "odea-vibe-test-3"); len(got) == len(tool) {
		t.Errorf("probe succeeded again: want the wrapped command, got %q", got)
	}
	if *probes != 3 {
		t.Errorf("probe calls: %d, want 3", *probes)
	}
}
