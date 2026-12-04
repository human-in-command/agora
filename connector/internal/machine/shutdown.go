package machine

// Stop a process identified by its pid AND its start time — never on the pid
// alone (a pid gets reused). Shared: zcode (a detached turn) and claude (a
// session Agora did not spawn).

import (
	"os"
	"time"

	"agora/connector/internal/contract"
)

// Shutdown: what Stop observed.
type Shutdown int

const (
	// ShutdownAlreadyDone: no process left at this pid (or a zombie): nothing to
	// stop.
	ShutdownAlreadyDone Shutdown = iota
	// ShutdownTermed: SIGTERM was enough, before the delay.
	ShutdownTermed
	// ShutdownKilled: still alive at the end of the delay, SIGKILL.
	ShutdownKilled
)

func (a Shutdown) String() string {
	switch a {
	case ShutdownTermed:
		return "SIGTERM"
	case ShutdownKilled:
		return "SIGKILL"
	}
	return "already exited"
}

// ShutdownSupported: can this system stop a process (Stop)? False on Windows
// (clean refusal: no group nor SIGTERM, only a brutal TerminateProcess,
// without the children). On macOS the signal is ported, but identity
// (ProcessStart) is not yet: Stop returns ErrNotSupported there, through
// the machine.
func ShutdownSupported() bool { return shutdownSupported }

// step: the period of the monitoring after a signal.
const step = 100 * time.Millisecond

// Stop stops process `pid` if it is still the one that started at `debut`
// (the form of m.ProcessStart): SIGTERM, then SIGKILL if it is still alive
// at the end of `delai`. The signal targets the process group when it is its
// leader (a turn or a session and its tools), otherwise the process alone —
// thus a conversation of the desktop app or of `claude rc`, which shares its
// host's group, is stopped without the host. Never the connector itself nor
// its group.
//
// Refusals (*contract.Refusal): invalid pid, unknown start, or reused pid
// (another process lives at this pid: nothing is sent). A missing primitive:
// *contract.ErrNotSupported. Still alive after SIGKILL: *contract.Failure.
func Stop(m contract.Machine, pid int, start string, timeout time.Duration) (Shutdown, error) {
	if pid <= 1 {
		return ShutdownAlreadyDone, contract.NewRefusal("invalid pid: %d", pid)
	}
	if pid == os.Getpid() {
		return ShutdownAlreadyDone, contract.NewRefusal("pid %d: the connector itself", pid)
	}
	if start == "" {
		return ShutdownAlreadyDone, contract.NewRefusal("pid %d: unknown start time, never stopping on pid alone", pid)
	}
	if !shutdownSupported {
		return ShutdownAlreadyDone, contract.NotSupported("process shutdown")
	}
	d, err := m.ProcessStart(pid)
	if err != nil {
		return ShutdownAlreadyDone, err
	}
	if d == "" || zombie(pid) {
		return ShutdownAlreadyDone, nil
	}
	if d != start {
		return ShutdownAlreadyDone, contract.NewRefusal("pid %d reused (start %s, expected %s): nothing stopped", pid, d, start)
	}
	target := signalTarget(pid)
	if err := signalProcess(target, false); err != nil {
		return ShutdownAlreadyDone, err
	}
	if awaitExit(m, pid, start, timeout) {
		return ShutdownTermed, nil
	}
	// Checked again right before SIGKILL: awaitExit has just seen it alive
	// and the same.
	if err := signalProcess(target, true); err != nil {
		return ShutdownAlreadyDone, err
	}
	if awaitExit(m, pid, start, 2*time.Second) {
		return ShutdownKilled, nil
	}
	return ShutdownKilled, contract.NewFailure("pid %d still alive after SIGKILL", pid)
}

// stillSame: process (pid, debut) is still alive (a zombie is finished).
func stillSame(m contract.Machine, pid int, start string) bool {
	d, err := m.ProcessStart(pid)
	return err == nil && d != "" && d == start && !zombie(pid)
}

// awaitExit: true as soon as (pid, debut) no longer lives, false at the
// end of the delay.
func awaitExit(m contract.Machine, pid int, start string, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	for {
		if !stillSame(m, pid, start) {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
		time.Sleep(step)
	}
}
