//go:build windows

package machine

// Windows 10 (1803 and later) and 11, amd64 and arm64:
//   - processes: OpenProcess (PROCESS_QUERY_LIMITED_INFORMATION), GetProcessTimes for the start time (FILETIME in decimal: the form of the `procStartFt` Claude Code writes in its registry on Windows, read in its 2.1.286 binary), Toolhelp32 for the parent, and the command line through NtQueryInformationProcess (ProcessCommandLineInformation);
//   - a parent born AFTER the child is a reused PID: ancestry stops there;
//   - local socket: AF_UNIX (standard library), peer through SIO_AF_UNIX_GETPEERPID; no uid: the peer's user is compared by SID, and the folder's ACL protects;
//   - lock: LockFileEx on a byte very far into the file (a Windows lock is mandatory: on byte 0, it would prevent reading the PID written inside);
//   - service: the "Agora" scheduled task, run and read by schtasks — service_windows.go (extracted from here, by responsibility);
//   - folder browser (`agora/host.fs.browse`): ListWindowsDir (browse_windows_pure.go), on the disk of repository discovery (discovery_windows.go).
//
// Not ported (capability "non", with its reason): the environment of another
// process (its PEB would have to be read).

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
)

type machineWindows struct{ skeleton }

func localePath() contract.Machine { return machineWindows{} }

func (machineWindows) Name() string { return "windows" }

// DetachedLaunchProven: true — holding the ZCode engine is ported there
// (process without a window, tree stopped by taskkill:
// sentinel_windows.go, in the tool).
func (machineWindows) DetachedLaunchProven() bool { return true }

// AllMeans: the means of the browser.
func (machineWindows) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/host.fs.browse": {
		Via: "sous-dossiers des racines permises du poste, sans casse, points de reparse jamais suivis, " +
			"jamais hors racines", Reliability: contract.Observed}}
}

// Browse: agora/host.fs.browse (ListWindowsDir on this machine).
func (machineWindows) Browse(path string, r *contract.Rules, approved func(string) bool) (*contract.Tree, error) {
	return ListWindowsDir(path, r, PersonalFolder(),
		WindowsDisk{Read: readWindowsDir, Stat: windowsStat}, approved)
}

// BrowseCondition follows `condition_parcourir`.
func (machineWindows) BrowseCondition(r *contract.Rules) string { return browseCondition(r) }

// System: version through RtlGetVersion (no manifest to lie), and native
// architecture (IsWow64Process2: an amd64 binary emulated on arm64 says
// arm64).
func (machineWindows) System() contract.System {
	v := windows.RtlGetVersion()
	s := contract.System{OS: "windows", Arch: runtime.GOARCH}
	if v != nil {
		s.Kernel = fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
		s.Version = WindowsName(v.MajorVersion, v.MinorVersion, v.BuildNumber)
	}
	var proc, native uint16
	if windows.IsWow64Process2(windows.CurrentProcess(), &proc, &native) == nil {
		if a := MachineArch(native); a != "" {
			s.Arch = a
		}
	}
	return s
}

const readRights = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE

// errMissing: the process does not exist (any more).
var errMissing = errors.New("process missing")

// start: the creation time (FILETIME, hundreds of ns since 1601) of a LIVING
// process. errMissing if it does not exist or has finished (a process object
// survives as long as a handle holds it: we wait for zero).
func start(pid int) (uint64, error) {
	if pid <= 0 || pid > 0xFFFFFFFF {
		return 0, errMissing
	}
	h, err := windows.OpenProcess(readRights, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return 0, errMissing
		}
		return 0, err
	}
	defer windows.CloseHandle(h)
	if ev, _ := windows.WaitForSingleObject(h, 0); ev == windows.WAIT_OBJECT_0 {
		return 0, errMissing
	}
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, err
	}
	return uint64(c.HighDateTime)<<32 | uint64(c.LowDateTime), nil
}

// ProcessStart: the creation time in decimal; "" if it does not exist.
func (machineWindows) ProcessStart(pid int) (string, error) {
	d, err := start(pid)
	if errors.Is(err, errMissing) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(d, 10), nil
}

// ProcessAlive: alive, and the same one if `debut` is given.
func (m machineWindows) ProcessAlive(pid int, expectedStart string) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	d, err := m.ProcessStart(pid)
	if err != nil {
		// Access denied: it exists, but we cannot say whether it is the same
		// one; without an expected time, it lives.
		return expectedStart == "", nil
	}
	if d == "" {
		return false, nil
	}
	return expectedStart == "" || expectedStart == d, nil
}

// toolhelpParent: the parent declared by the Toolhelp32 snapshot.
func toolhelpParent(pid int) (int, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ProcessID) == pid {
			return int(e.ParentProcessID), nil
		}
	}
	return 0, errMissing
}

// ErrPIDReused: the declared parent was born after the child.
var ErrPIDReused = errors.New("parent started after child: PID reused")

// Parent: Toolhelp32, then the start time guard.
func (machineWindows) Parent(pid int) (int, error) {
	p, err := toolhelpParent(pid)
	if err != nil {
		return 0, err
	}
	if p <= 0 {
		return 0, nil
	}
	dp, err := start(p)
	if err != nil {
		return 0, err // dead or unreadable parent: ancestry stops
	}
	if de, err := start(pid); err == nil && !PlausibleParent(dp, de) {
		return 0, ErrPIDReused
	}
	return p, nil
}

// CommandLine: ProcessCommandLineInformation (Windows 8.1 and later),
// split like CommandLineToArgvW.
func (machineWindows) CommandLine(pid int) ([]string, error) {
	if pid <= 0 {
		return nil, errMissing
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	buffer := make([]byte, 4096)
	for {
		var n uint32
		err = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation,
			unsafe.Pointer(&buffer[0]), uint32(len(buffer)), &n)
		if (errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) || errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL)) &&
			int(n) > len(buffer) && n < 1<<20 {
			buffer = make([]byte, n)
			continue
		}
		break
	}
	if err != nil {
		return nil, err
	}
	line := (*windows.NTUnicodeString)(unsafe.Pointer(&buffer[0])).String()
	if strings.TrimSpace(line) == "" {
		return nil, nil
	}
	return windows.DecomposeCommandLine(line)
}

// The lock: a byte far into the file (see the header).
const (
	lockOffsetLow  = 0xFFFFFFFE
	lockOffsetHigh = 0x7FFFFFFF
)

func lockRegion() *windows.Overlapped {
	return &windows.Overlapped{Offset: lockOffsetLow, OffsetHigh: lockOffsetHigh}
}

type windowsLock struct{ f *os.File }

func (v *windowsLock) Release() error {
	if v.f == nil {
		return nil
	}
	_ = windows.UnlockFileEx(windows.Handle(v.f.Fd()), 0, 1, 0, lockRegion())
	err := v.f.Close()
	v.f = nil
	return err
}

// Lock: non-blocking exclusive LockFileEx; the PID is written inside. nil,
// nil if it is already held.
func (machineWindows) Lock(path string) (contract.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, lockRegion())
	if err != nil {
		f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, nil
		}
		return nil, err
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return &windowsLock{f}, nil
}

// FileLockHeld: is a lock (Lock) held on this open file? No-blocking
// shared probe, released at once.
func FileLockHeld(f *os.File) bool {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, lockRegion())
	if err == nil {
		_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, lockRegion())
		return false
	}
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING)
}

// ListenLocal: an AF_UNIX socket (Windows 10 1803 and later). The folder
// and its ACL are set by the local server (ProtectDir).
func (machineWindows) ListenLocal(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}

// SIO_AF_UNIX_GETPEERPID: _WSAIOR(IOC_VENDOR, 256) (afunix.h).
const sioAFUnixGetPeerPID = 0x58000100

// OtherUID: the "uid" returned by Pair for a peer of ANOTHER user (Windows
// has no uid: os.Getuid() is -1; any other number is refused by the local
// server).
const OtherUID = -2

// Peer: the peer's PID (SIO_AF_UNIX_GETPEERPID), and the "uid": that of the
// current process if the peer's token carries the same user SID, OtherUID
// otherwise. Unreadable SID: the folder's ACL is authoritative.
func (machineWindows) Peer(c net.Conn) (int, int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, 0, contract.NotSupported("pair d'une connexion non Unix")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var pid uint32
	var errSock error
	if err := raw.Control(func(fd uintptr) {
		var n uint32
		errSock = windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID, nil, 0,
			(*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	}); err != nil {
		return 0, 0, err
	}
	if errSock != nil {
		return 0, 0, errSock
	}
	if same, err := sameUser(int(pid)); err == nil && !same {
		return int(pid), OtherUID, nil
	}
	return int(pid), os.Getuid(), nil
}

// sameUser: does the process token carry our SID?
func sameUser(pid int) (bool, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return false, err
	}
	defer tok.Close()
	itself, err := tok.GetTokenUser()
	if err != nil {
		return false, err
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return itself.User.Sid.Equals(self.User.Sid), nil
}

// LogHint: the log file (schtasks has no consultable log; `--journal`,
// set by TaskXML, writes in agora.log).
func (machineWindows) LogHint() string {
	return "journal : " + filepath.Join(PersonalFolder(), ".agora", "journal", "agora.log")
}

// BrowserCommand: `rundll32 url.dll,FileProtocolHandler <address>`.
func BrowserCommand(address string) *exec.Cmd {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
}

// Capabilities: what differs from POSIX (squelette).

// ACLProtection: no POSIX permissions on Windows — the "user only" ACL
// protects the single folder.
func (machineWindows) ACLProtection() bool { return true }

// ReliableHomeVariable: false — a Git Bash HOME is never %USERPROFILE%.
func (machineWindows) ReliableHomeVariable() bool { return false }

// SystemErrorName: the Win32/Winsock table (errors_windows.go).
func (machineWindows) SystemErrorName(code uintptr) string { return WindowsErrorName(code) }
