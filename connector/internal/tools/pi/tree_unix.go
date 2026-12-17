//go:build !windows

package pi

// The process tree of a turn outside Windows: its own process group, killed as
// a whole, SIGTERM then SIGKILL. wrapCommand is the identity on POSIX (the
// `pi` bin is a node script with a shebang, exec'd directly).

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

func wrapCommand(argv []string, env *[]string) []string { return argv }

func reapChild(pid int) error {
	if pid <= 0 {
		return errors.New("no child to reap")
	}
	var ws syscall.WaitStatus
	_, err := syscall.Wait4(pid, &ws, 0, nil)
	return err
}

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

func leaderState(line string) string {
	_, c, err := machine.StatFields(line)
	if err != nil || len(c) == 0 {
		return ""
	}
	return c[0]
}

func leaderExited(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	return leaderState(string(b)) == "Z"
}
