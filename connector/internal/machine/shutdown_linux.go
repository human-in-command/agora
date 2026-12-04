//go:build linux

package machine

import (
	"os"
	"strconv"
)

// zombie: the process is finished but not yet reaped by its parent (state Z
// of /proc/<pid>/stat) — there is nothing left to stop.
func zombie(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	_, c, err := StatFields(string(b))
	return err == nil && len(c) > 0 && c[0] == "Z"
}
