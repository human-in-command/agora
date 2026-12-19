//go:build linux

package machine

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

// probeTrial: a fake probeScope (injected variable) that counts its calls
// and captures the environment the real probe would pass (userSystemdEnv),
// answering a scripted sequence — no process is started.
type probeTrial struct {
	calls int
	envs  [][]string
}

// trialProbe: no XDG_RUNTIME_DIR in the connector's environment, a user
// runtime dir that exists, binaries found, and the fake probe above.
func trialProbe(t *testing.T, answers []bool) (*probeTrial, string) {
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
	tr := &probeTrial{}
	probeScope = func(string) bool {
		tr.envs = append(tr.envs, userSystemdEnv())
		a := answers[tr.calls]
		tr.calls++
		return a
	}
	return tr, fmt.Sprintf("/run/user/%d", os.Getuid())
}

// containsEnv: does the environment carry the exact k=v entry?
func containsEnv(env []string, kv string) bool {
	for _, e := range env {
		if e == kv {
			return true
		}
	}
	return false
}

// #1069: the probe and the launch receive the same XDG_RUNTIME_DIR value.
func TestOutsideServiceSameXdgRuntimeDirAsProbe(t *testing.T) {
	tr, run := trialProbe(t, []bool{true, true})
	tool := []string{"vibe", "--prompt"}

	// Without XDG_RUNTIME_DIR: the launch carries the addition (env prefix —
	// env execs, same PID) and the probe's environment carries the same value.
	got := OutsideService(tool, "odea-vibe-test-a")
	want := []string{"/usr/bin/env", "XDG_RUNTIME_DIR=" + run, "/usr/bin/systemd-run",
		"--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-a", "--description=odea-vibe-test-a", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch without XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}
	if tr.calls != 1 {
		t.Fatalf("probe calls: %d, want 1", tr.calls)
	}
	if !containsEnv(tr.envs[0], "XDG_RUNTIME_DIR="+run) {
		t.Errorf("probe environment carries no XDG_RUNTIME_DIR=%s while the launch prefix does: %q", run, tr.envs[0])
	}

	// With XDG_RUNTIME_DIR set: no addition on either side — the probe
	// inherits the variable, the launch carries no prefix.
	t.Setenv("XDG_RUNTIME_DIR", "/custom/run")
	got = OutsideService(tool, "odea-vibe-test-b")
	want = []string{"/usr/bin/systemd-run", "--user", "--scope", "--collect", "--quiet",
		"--unit=odea-vibe-test-b", "--description=odea-vibe-test-b", "--", "vibe", "--prompt"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("launch with XDG_RUNTIME_DIR:\n got %q\nwant %q", got, want)
	}
	if !containsEnv(tr.envs[1], "XDG_RUNTIME_DIR=/custom/run") {
		t.Errorf("probe environment does not inherit XDG_RUNTIME_DIR=/custom/run: %q", tr.envs[1])
	}
}

// The env binary is looked up before the probe: when the addition cannot be
// carried, the command goes as is and the probe is not run for nothing.
func TestOutsideServiceEnvLookupBeforeProbe(t *testing.T) {
	tr, _ := trialProbe(t, []bool{true})
	lookPathFunc = func(name string) (string, error) {
		switch name {
		case "systemd-run":
			return "/usr/bin/systemd-run", nil
		case "vibe":
			return "/usr/bin/vibe", nil
		}
		return "", fmt.Errorf("not found: %s", name) // no "env"
	}
	tool := []string{"vibe", "--prompt"}
	if got := OutsideService(tool, "odea-vibe-test-c"); !reflect.DeepEqual(got, tool) {
		t.Errorf("no env binary: got %q, want the command as is %q", got, tool)
	}
	if tr.calls != 0 {
		t.Errorf("probe ran %d times although the addition cannot be carried", tr.calls)
	}
}

// #1069: a systemd-run that fails after a successful probe. The fake probe
// succeeds for the first launch, then fails: the next launch re-probes and
// the command goes as is — a systemd-run failure is never read as the
// tool's error — and the probe is replayed again before the following one.
func TestOutsideServiceReprobesBeforeEveryLaunch(t *testing.T) {
	tr, _ := trialProbe(t, []bool{true, false, true})
	tool := []string{"vibe", "--prompt"}

	// Launch 1: the probe succeeds → wrapped.
	if got := OutsideService(tool, "odea-vibe-test-1"); len(got) == len(tool) {
		t.Errorf("probe succeeded: want the wrapped command, got %q", got)
	}
	if tr.calls != 1 {
		t.Fatalf("probe calls: %d, want 1", tr.calls)
	}

	// systemd-run fails after the successful probe: the next launch
	// re-probes and goes as is.
	if got := OutsideService(tool, "odea-vibe-test-2"); !reflect.DeepEqual(got, tool) {
		t.Errorf("failing systemd-run: got %q, want the command as is %q", got, tool)
	}
	if tr.calls != 2 {
		t.Errorf("probe calls: %d, want 2 (replayed before the next launch)", tr.calls)
	}

	// The probe is replayed again before the following launch.
	if got := OutsideService(tool, "odea-vibe-test-3"); len(got) == len(tool) {
		t.Errorf("probe succeeded again: want the wrapped command, got %q", got)
	}
	if tr.calls != 3 {
		t.Errorf("probe calls: %d, want 3", tr.calls)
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
