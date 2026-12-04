//go:build !windows

package main

import (
	"fmt"
	"os"

	"agora/connector/internal/contract"
	"agora/connector/internal/state"
)

// beforeService: nothing outside Windows (journald and ExecStopPost take care
// of it).
func beforeService(argv []string) []string { return argv }

// afterLock: nothing outside Windows (the guard is the unit's
// ExecStopPost).
func afterLock(contract.Machine, state.Paths, []contract.Lock, bool, func(string)) {}

// restartAfterFallback: failing exit, the service manager restarts the
// restored version.
func restartAfterFallback(contract.Machine, state.Paths, string, func(string)) { os.Exit(1) }

// restartAfterUpdate: exec of the new binary (same PID: systemd and launchd
// see nothing); on failure, exit, the manager restarts.
func restartAfterUpdate(_ contract.Machine, ch state.Paths, _ string, log func(string)) {
	if err := restartOn(ch.Binary); err != nil {
		log(fmt.Sprintf("relance impossible (%v) : sortie, le gestionnaire de services relance", err))
	}
	os.Exit(0)
}
