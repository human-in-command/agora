//go:build !windows

package opencode

// The process tree of a turn outside Windows: its own process group, killed as a
// whole (the CLI and its worker), SIGTERM then SIGKILL.

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"agora/connector/internal/machine"
)

func prepareTree(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func hideWindow(*exec.Cmd) {}

// reapChild: the pid is still a child of this process — a restart of the
// connector with the same pid (update) keeps its children. We wait for it and
// reap it: without that, its exit would stay a zombie nobody would ever reap.
// Error (ECHILD…): it is not ours, a real restart handed it elsewhere — the probe
// of the re-adopted turn follows.
func reapChild(pid int) error {
	if pid <= 0 {
		return errors.New("no child to reap")
	}
	var ws syscall.WaitStatus
	_, err := syscall.Wait4(pid, &ws, 0, nil)
	return err
}

// waitWriters: the leader is already reaped. Its children may have
// inherited the output file: we give them at most outputsWait to write the end
// of the result there. Empty group: we read at once.
func waitWriters(pid int) {
	if pid <= 0 {
		return
	}
	end := time.Now().Add(outputsWait)
	for time.Now().Before(end) {
		if syscall.Kill(-pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stopPid: the tree of a re-adopted turn, of which we only have the pid (the
// connector that started it is dead). The pid is that of the leader, head of its
// group.
func stopPid(pid int) error {
	if pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return syscall.Kill(pid, syscall.SIGKILL)
	}
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		if syscall.Kill(-pid, 0) != nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return nil
}

func stopTree(c *exec.Cmd, done <-chan struct{}) error {
	pid := c.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return c.Process.Kill()
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return nil
}

// activeTree: the turn's process is still running. kill 0 also answers for a
// zombie (measured: the leader wrote its answer, it is in state Z, Wait has not
// reaped it yet): that is no longer a turn in progress.
func activeTree(c *exec.Cmd) bool {
	if c == nil || c.Process == nil {
		return false
	}
	pid := c.Process.Pid
	if leaderExited(pid) {
		return false
	}
	return syscall.Kill(-pid, 0) == nil
}

// leaderState: the state field of a /proc/<pid>/stat line ("": unreadable).
func leaderState(line string) string {
	_, c, err := machine.StatFields(line)
	if err != nil || len(c) == 0 {
		return ""
	}
	return c[0]
}

// leaderExited: the turn's process is a zombie. Outside Linux, /proc does not
// exist: we conclude nothing, kill 0 remains the judge.
func leaderExited(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	return leaderState(string(b)) == "Z"
}

// stopPID kills the group of a readopted turn, of which only the pid is known.
// No SIGTERM: a turn that wrote nothing has nothing to save, and its output may
// have been opened without O_APPEND.
func stopPID(pid int) {
	if syscall.Kill(-pid, syscall.SIGKILL) != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
