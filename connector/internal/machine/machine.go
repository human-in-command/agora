// Package machine carries the system primitives (contrat.Machine), one
// implementation per system, chosen at compile time (build tags): linux.go,
// darwin.go, windows.go.
//
// Linux is complete; macOS and Windows remain skeletons for process
// detection and the folder browser (POSIX): what is not ported returns
// contract.ErrNotSupported, and the capability that depends on it becomes "no,
// because…". The Service (pointer 1) and the PATH Pointer (pointer 3) are
// written for the three systems, but not proven on macOS and Windows, for
// lack of a machine.
package machine

import (
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
)

// LocalePath: the machine the binary runs on.
func LocalePath() contract.Machine { return localePath() }

// BuildTarget: `linux-amd64`, `darwin-arm64`, `windows-amd64`… the Go target
// of the compiled binary (`version.Target`, key of the publication manifest)
// — distinct from `System()`: on Linux, the latter returns the architecture
// as `uname` names it ("x86_64"), not the GOARCH convention.
func BuildTarget() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Platform: Python's `sys.platform`, for identical messages
// (`local.Platform`, which used to be a `runtime.GOOS` outside `machine`).
func Platform() string {
	switch LocalePath().Name() {
	case "windows":
		return "win32"
	default:
		return LocalePath().Name()
	}
}

// agoraLogPath returns ~/.agora/logs/agora.log, falling back to legacy
// ~/.agora/journal/agora.log when only the legacy directory exists.
func agoraLogPath() string {
	base := filepath.Join(PersonalFolder(), ".agora")
	canonical := filepath.Join(base, "logs")
	legacy := filepath.Join(base, "journal")
	if !Exists(canonical) && Exists(legacy) {
		return filepath.Join(legacy, "agora.log")
	}
	return filepath.Join(canonical, "agora.log")
}

// skeleton: what is ported nowhere yet. Machines embed it and replace what
// they can do.
type skeleton struct{}

func (skeleton) System() contract.System {
	return contract.System{OS: runtime.GOOS, Arch: runtime.GOARCH}
}
func (skeleton) ProcessAlive(int, string) (bool, error) {
	return false, contract.NotSupported("processus_vivant")
}
func (skeleton) Parent(int) (int, error) { return 0, contract.NotSupported("parent of a process") }
func (skeleton) ProcessStart(int) (string, error) {
	return "", contract.NotSupported("process start time")
}
func (skeleton) CommandLine(int) ([]string, error) {
	return nil, contract.NotSupported("command line of a process")
}
func (skeleton) Lock(string) (contract.Lock, error) {
	return nil, contract.NotSupported("file lock")
}
func (skeleton) ListenLocal(string) (net.Listener, error) {
	return nil, contract.NotSupported("local socket (listen)")
}
func (skeleton) Peer(net.Conn) (int, int, error) {
	return 0, 0, contract.NotSupported("socket peer")
}
func (skeleton) Service() contract.Service            { return nil }
func (skeleton) InstallPathPointer() contract.Pointer { return nil }
func (skeleton) LogHint() string                      { return "" }

// Capabilities: the default values are those of POSIX (linux, darwin);
// windows.go replaces them where it differs.
func (skeleton) ACLProtection() bool            { return false }
func (skeleton) GraphicalDisplay() bool         { return true }
func (skeleton) ReliableHomeVariable() bool     { return true }
func (skeleton) SystemErrorName(uintptr) string { return "" }
func (skeleton) DetachedLaunchProven() bool     { return false }

// ErrUnreadableStat: /proc/<pid>/stat malformed.
var ErrUnreadableStat = errors.New("unreadable stat")

// StatFields cuts a line of /proc/<pid>/stat. The name (field 2) is between
// parentheses and can contain spaces and parentheses: we cut at the LAST
// closing parenthesis. Returns the fields from the 3rd (state), so champs[0]
// = field 3, the parent (field 4) = champs[1], the start (22) = champs[19].
func StatFields(line string) (name string, fields []string, err error) {
	opens := strings.IndexByte(line, '(')
	closed := strings.LastIndexByte(line, ')')
	if opens < 0 || closed < opens {
		return "", nil, ErrUnreadableStat
	}
	return line[opens+1 : closed], strings.Fields(line[closed+1:]), nil
}

// StatParent: field 4.
func StatParent(line string) (int, error) {
	_, c, err := StatFields(line)
	if err != nil || len(c) < 2 {
		return 0, ErrUnreadableStat
	}
	return strconv.Atoi(c[1])
}

// StatStart: field 22 (in clock ticks since boot), as is.
func StatStart(line string) (string, error) {
	_, c, err := StatFields(line)
	if err != nil || len(c) < 20 {
		return "", ErrUnreadableStat
	}
	return c[19], nil
}
