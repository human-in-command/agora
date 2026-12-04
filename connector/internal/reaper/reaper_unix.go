//go:build !windows

package reaper

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// children: the pids whose parent is this process (`/proc/<pid>/stat`, 4th
// field). Without /proc (macOS): none — nothing is reaped, as before.
func children() []int {
	return childrenOf(os.Getpid())
}

func childrenOf(parent int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if p, _, ok := Stat(pid); ok && p == parent {
			out = append(out, pid)
		}
	}
	return out
}

// Stat: the parent and the state (R, S, Z…) of the process, read from
// `/proc/<pid>/stat`; the name can contain spaces and parentheses: we read
// after the last ")".
func Stat(pid int) (parent int, currentState string, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, "", false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, "", false
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 2 {
		return 0, "", false
	}
	parent, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", false
	}
	return parent, fields[0], true
}

// waitNonBlocking: `wait4(pid, WNOHANG)`. True if the child is reaped,
// or if it is no longer ours (ECHILD: already reaped elsewhere) — removed
// silently; false if it is still alive.
func waitNonBlocking(pid int) bool {
	var ws syscall.WaitStatus
	for {
		p, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return errors.Is(err, syscall.ECHILD)
		}
		return p == pid
	}
}
