//go:build linux

package machine

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

// probeScope: does user systemd accept a transient scope? The very
// operation, on `true` (a variable: trials replace it). A success is kept; a
// failure is probed again after probeRetry (the user manager can come
// back).
var probeScope = func(systemdRun string) bool {
	cmd, end := CommandWithTimeout(10*time.Second, systemdRun, "--user", "--scope", "--collect", "--quiet",
		fmt.Sprintf("--unit=agora-sonde-%d-%d", os.Getpid(), time.Now().UnixNano()), "--", "true")
	defer end()
	cmd.Env = userSystemdEnv()
	return cmd.Run() == nil
}

const probeRetry = 5 * time.Minute

var (
	scopeMu     sync.Mutex
	scopeOK     bool
	scopeProbed time.Time
)

// userSystemdEnv: the environment, with XDG_RUNTIME_DIR if missing
// (the user manager's bus is there) — like systemctl().
func userSystemdEnv() []string {
	env := os.Environ()
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		if run := fmt.Sprintf("/run/user/%d", os.Getuid()); IsDir(run) {
			env = append(env, "XDG_RUNTIME_DIR="+run)
		}
	}
	return env
}

// scopeAvailable: systemd-run is there, trials do not forbid systemd
// (AGORA_SANS_SYSTEMCTL=1), and the probe succeeded; returns its path.
func scopeAvailable() (string, bool) {
	if NoSystemctl() {
		return "", false
	}
	exe, err := exec.LookPath("systemd-run")
	if err != nil {
		return "", false
	}
	scopeMu.Lock()
	defer scopeMu.Unlock()
	if !scopeOK && (scopeProbed.IsZero() || time.Since(scopeProbed) > probeRetry) {
		scopeOK, scopeProbed = probeScope(exe), time.Now()
	}
	return exe, scopeOK
}

// OutsideService: `cmd` in a transient scope `unite` if user systemd allows
// it, otherwise as is. The environment passed to the command must keep
// XDG_RUNTIME_DIR (the connector's one carries it).
func OutsideService(cmd []string, unit string) []string {
	if len(cmd) == 0 {
		return cmd
	}
	// A binary that cannot be found leaves as is: its error stays its own
	// (FileNotFoundError), not a systemd-run failure.
	if _, err := exec.LookPath(cmd[0]); err != nil {
		return cmd
	}
	exe, ok := scopeAvailable()
	if !ok {
		return cmd
	}
	return OutOfServiceCommand(exe, cmd, unit)
}
