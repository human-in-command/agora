package operations

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
)

const maxCommLen = 64

// readProcComm reads a process's short command name from <procRoot>/<pid>/comm.
// It returns an empty string on any read error or invalid pid.
func readProcComm(procRoot string, pid int) string {
	if procRoot == "" || pid <= 0 {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	comm := strings.TrimSpace(strings.ToValidUTF8(string(raw), ""))
	comm = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, comm)
	if len(comm) > maxCommLen {
		comm = comm[:maxCommLen]
	}
	return comm
}

// parentProcessInfo resolves the parent PID and parent command name for a peer process.
func parentProcessInfo(m contract.Machine, pid int, aPID bool) (ppid int, comm string, ok bool) {
	if !aPID || pid <= 0 || m == nil {
		return 0, "", false
	}
	p, err := m.Parent(pid)
	if err != nil || p <= 0 {
		return 0, "", false
	}
	return p, readParentComm(p), true
}

// formatParentDiagnostic formats parent process metadata for unknown_session log entries.
func formatParentDiagnostic(ppid int, comm string, ok bool) string {
	if !ok || ppid <= 0 {
		return ""
	}
	if comm != "" {
		return fmt.Sprintf(", ppid %d, parent_comm %q", ppid, comm)
	}
	return fmt.Sprintf(", ppid %d", ppid)
}
