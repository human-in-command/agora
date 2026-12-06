package main

// What the update and `agora state` say about the connector — "restarted"
// only if the new version answers, "absent" when no connector serves the
// machine. Pure texts (tested on any system); `goos` chooses the remedy.

import (
	"fmt"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/shim"
	"agora/connector/internal/update"
)

// serviceRemedy: the command that restarts the service, and where to read
// its log. `tenu`: a process still holds the lock (stop it first).
func serviceRemedy(goos string, held bool) string {
	switch goos {
	case "windows":
		if held {
			return "schtasks /End /TN Agora, then schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log"
		}
		return "schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log"
	case "darwin":
		return "launchctl kickstart -k gui/$(id -u)/org.agora.poste; log: ~/.agora/journal/agora.log"
	}
	return "systemctl --user restart agora.service; log: journalctl --user -u agora.service"
}

// restartLine: after an update, the version the socket says (`vue`, "":
// does not say it) against the expected one; `repond`: the socket answers.
// ok: the new one answers.
func restartLine(expectedOne, view string, answers bool, goos string) (string, bool) {
	switch {
	case view == expectedOne && view != "":
		return "service restarted on the new version (" + expectedOne + " answers on the socket)", true
	case !answers:
		return "service NOT restarted: connector absent, no socket answers → " + serviceRemedy(goos, false), false
	case view == "":
		return "service NOT restarted on the new version: the connector that answers does not say its version (before 0.1.40)" +
			" (" + expectedOne + " expected) → " + serviceRemedy(goos, true), false
	}
	return "service NOT restarted on the new version: the connector that answers is on " + view +
		" (" + expectedOne + " expected) → " + serviceRemedy(goos, true), false
}

// connectorMissingLine: `agora state` when the socket does not answer.
// `tenu`: a process holds the connector's lock, `pid` (0: unreadable).
func connectorMissingLine(address string, err error, held bool, pid int, goos string) string {
	if held {
		who := "a process"
		if pid > 0 {
			who = fmt.Sprintf("process %d", pid)
		}
		return fmt.Sprintf("connector: ABSENT in fact — %s holds the connector's lock but its socket does not answer (socket %s: %v) → %s",
			who, address, err, serviceRemedy(goos, true))
	}
	return fmt.Sprintf("connector: ABSENT — no connector runs on this machine (socket %s: %v) → %s",
		address, err, serviceRemedy(goos, false))
}

// refusedLockLine: the log of the instance that stops on the held lock.
// `version`: the one the holder's socket says ("": does not say it);
// `repond`: its socket answers.
func refusedLockLine(path string, pid int, version string, answers bool, reason string) string {
	switch {
	case !answers:
		return fmt.Sprintf("another connector holds the lock (%s, pid %d) but its socket does not answer: stopping (%s);"+
			" connector ABSENT in fact until it answers", path, pid, reason)
	case version == "":
		version = "unknown: its socket does not report it"
	}
	return fmt.Sprintf("another connector is already running on this machine (lock %s, pid %d, version %s): stopping (%s)",
		path, pid, version, reason)
}

// socketState: does the connector's socket answer, the binary version it says
// ("": does not say it, before 0.1.40 — update.PingVersion), and does it know
// `signal`.
func socketState(m contract.Machine, d time.Duration, signal string) (v string, answers, known bool) {
	rep := shim.Ping(m, d)
	if rep == nil {
		return "", false, false
	}
	if l, ok := rep["signals"].([]any); ok {
		for _, x := range l {
			known = known || x == signal
		}
	}
	return update.PingVersion(rep), true, known
}

// awaitVersion: until `delai`, for the socket to answer with `attendue`;
// returns the last version seen ("": does not say it) and whether it
// answers.
func awaitVersion(m contract.Machine, expectedOne string, timeout time.Duration) (string, bool) {
	end := time.Now().Add(timeout)
	for {
		v, answers, _ := socketState(m, 2*time.Second, "")
		if v == expectedOne || !time.Now().Before(end) {
			return v, answers
		}
		time.Sleep(time.Second)
	}
}

// shutdownBeforeRestartDecision: `agora update` (Windows), before
// restarting the task — send the stop signal to the connector in place? Its
// version `view` ("": it does not say it); `shutdown`: it knows the signal.
// Unknown version but known signal (0.1.39): sent, it is the one that judges
// (update.AcceptShutdown). The line: what must be said ("": nothing).
func shutdownBeforeRestartDecision(view string, answers, shutdown bool, fresh string) (bool, string) {
	switch {
	case !answers:
		return false, "" // nothing is running: the task will start it
	case view != "" && !update.Older(view, fresh):
		return false, ""
	case !shutdown:
		if view == "" {
			view = "unknown version"
		}
		return false, fmt.Sprintf("connector in place: %s, which does not know how to stop on request; the new version will take over at startup", view)
	}
	return true, ""
}
