//go:build windows

package machine

// Windows: no stop (ShutdownSupported false) — neither group nor SIGTERM; only
// TerminateProcess, brutal and without the children. Stop refuses before
// getting here.
const shutdownSupported = false

func signalTarget(pid int) int { return pid }

func signalProcess(int, bool) error { return nil }

func zombie(int) bool { return false }
