//go:build windows

package main

// Starting the service on Windows:
//   - `--journal` (set by the scheduled task): the error output, where the service writes its log, goes to `~/.agora/journal/agora.log` (rotating, 5 × 1 MB): the task has no journald (beforeService);
//   - the update guard that, on Linux, is the unit's ExecStopPost (`mettre-a-jour --apres-arret`): here, the STARTS of the version on trial are counted (update.AtStartupLock), once the single-instance lock is taken — an instance stopped on the lock has not failed its start — and the previous version is restored, then restarted, if the trial failed (afterLock);
//   - the restarts (after an update, after a rollback): a running executable cannot be replaced, the new process is started beside it, and the old one only exits after seeing it answer on the socket; otherwise it restarts the scheduled task — never a machine without a connector without the log saying so (checkedRestart).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
	"agora/connector/internal/journal"
	"agora/connector/internal/state"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

// restartWait: the time left to a restarted process to answer on the
// socket (configuration, tool detection, socket).
const restartWait = 45 * time.Second

// beforeService: returns the arguments of `connecteur` without `--journal`.
func beforeService(argv []string) []string {
	var rest []string
	toFile := false
	for _, a := range argv {
		if a == "--journal" {
			toFile = true
			continue
		}
		rest = append(rest, a)
	}
	ch, err := state.Here()
	if err != nil {
		return rest
	}
	if toFile {
		if f, err := journal.Open(ch.Journal); err == nil {
			os.Stdout, os.Stderr = f, f
			// The runtime's panics too.
			_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
			_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, windows.Handle(f.Fd()))
		}
	}
	return rest
}

// afterLock: once the lock is taken, the version on trial that restarts
// too much, or was not ready in time, gives way to the previous one,
// restarted at once. `service` false (`--une-fois`): nothing is counted.
func afterLock(m contract.Machine, ch state.Paths, locks []contract.Lock, service bool, log func(string)) {
	exe, err := os.Executable()
	if !service || err != nil || !strings.EqualFold(filepath.Dir(exe), ch.Bin) {
		return // a binary outside ~/.agora/bin (trial, compilation)
	}
	e := update.Read(ch.Update)
	if e.Trial == "" || e.Trial != version.Version || e.Ready {
		return
	}
	now := time.Now().UTC()
	e2, rollBack := update.AtStartupLock(e, version.Version, now, true)
	_ = update.Write(ch.Update, e2)
	if !rollBack {
		return
	}
	reason := update.FallbackReason(e2, now)
	v, err := update.RollBack(ch)
	if err != nil {
		log(fmt.Sprintf("mise à jour : version %s en échec (%s), retour arrière impossible (%v) : elle sert quand même", e.Trial, reason, err))
		return
	}
	log(fmt.Sprintf("mise à jour : la version %s ne démarre pas (%s) : retour à %s, %s refusée jusqu'à la suivante", v, reason, e.Previous, v))
	for _, vr := range locks {
		_ = vr.Release()
	}
	checkedRestart(m, ch.Binary, e.Previous, log)
}

// restartAfterFallback: the version on trial was not ready in time
// (updateGuard) and the previous one is restored: the service closes and
// restarts (without it, nothing would restart a process outside the task).
func restartAfterFallback(m contract.Machine, ch state.Paths, previousOne string, log func(string)) {
	if closeService != nil {
		closeService()
	}
	checkedRestart(m, ch.Binary, previousOne, log)
}

// restartAfterUpdate: the hourly update is installed, the service is closed
// (lock and socket released): the new version is started and seen answering
// before exiting.
func restartAfterUpdate(m contract.Machine, ch state.Paths, fresh string, log func(string)) {
	checkedRestart(m, ch.Binary, fresh, log)
}

// checkedRestart: starts `binaire` (same arguments), waits for the socket
// to answer with `attendue`, logs it, and exits. Without an answer: says so
// (connector absent), restarts the scheduled task and exits with a failure
// (RestartOnFailure takes over if this process is the task's one).
func checkedRestart(m contract.Machine, binary, expectedOne string, log func(string)) {
	pid, err := startOn(binary)
	if err != nil {
		log(fmt.Sprintf("relance sur %s impossible (%v) : connecteur ABSENT ; relance de la tâche planifiée", binary, err))
		restartTask(m, log)
		os.Exit(1)
	}
	view, answers := awaitVersion(m, expectedOne, restartWait)
	if view == expectedOne {
		log(fmt.Sprintf("relancé sur %s (pid %d) : la socket répond", expectedOne, pid))
		os.Exit(0)
	}
	if answers && view == "" {
		// A version from before 0.1.40 does not say its own: after falling
		// back to it, answering is enough.
		log(fmt.Sprintf("relancé sur %s (pid %d) : la socket répond (sans dire sa version, d'avant 0.1.40)", expectedOne, pid))
		os.Exit(0)
	}
	what := "aucune socket ne répond : connecteur ABSENT"
	if view != "" {
		what = "la socket répond en " + view
	}
	log(fmt.Sprintf("relance sur %s (pid %d) : %s après %s ; relance de la tâche planifiée", expectedOne, pid, what, restartWait))
	restartTask(m, log)
	os.Exit(1)
}

// restartTask: `schtasks /Run /TN Agora` (no effect if the task is
// running).
func restartTask(m contract.Machine, log func(string)) {
	if s := m.Service(); s != nil {
		if err := s.Start(); err != nil {
			log(fmt.Sprintf("relance de la tâche impossible (%v) → schtasks /Run /TN Agora", err))
		}
	}
}
