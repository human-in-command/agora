//go:build !windows

package main

// Outside Windows, no takeover — systemd (restart, KillMode=control-group)
// and launchd (kickstart -k) stop the instance in place themselves before
// starting another one. The refusal is only better said (pid, version,
// connector absent in fact).

import (
	"os"
	"time"

	"odea/connector/internal/contract"
	"odea/connector/internal/state"
	"odea/connector/internal/update"
)

func takeOver(m contract.Machine, path string, _ state.Paths, _ bool, log func(string)) contract.Lock {
	raw, _ := os.ReadFile(path)
	vs, answers, _ := socketState(m, 3*time.Second, "")
	log(refusedLockLine(path, update.ReadLockPID(raw), vs, answers, "single instance"))
	return nil
}

// stopBeforeRestart: nothing, the service manager takes care of it.
func stopBeforeRestart(contract.Machine, string, func(string)) {}
