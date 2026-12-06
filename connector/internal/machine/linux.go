//go:build linux

package machine

// Linux (and WSL2, which is a Linux): /proc, flock, POSIX paths
// (`MachineLinux` of agora_machine.py, ported as is).

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"agora/connector/internal/contract"
)

type linux struct {
	skeleton
	proc string
}

func localePath() contract.Machine { return linux{proc: "/proc"} }

func (linux) Name() string { return "linux" }

func (linux) PointerPath() contract.Pointer { return unixLink{} }

// GraphicalDisplay: on Linux, nothing says "there is a display" without
// reading DISPLAY/WAYLAND_DISPLAY (no service to query).
func (linux) GraphicalDisplay() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// DetachedLaunchProven: the detached spawn of ZCode has only been tried
// on Linux (even if the LancerDetache primitive is also ported on Windows) —
// a usage restriction, not a technical absence.
func (linux) DetachedLaunchProven() bool { return true }

// BrowserCommand: `xdg-open <address>`.
func BrowserCommand(address string) *exec.Cmd { return exec.Command("xdg-open", address) }

// System follows `systeme_du_poste`: uname (without a subprocess), WSL,
// /etc/os-release.
func (linux) System() contract.System {
	var u syscall.Utsname
	s := contract.System{OS: "linux"}
	if syscall.Uname(&u) == nil {
		s.Kernel = utsText(u.Release[:])
		s.Arch = strings.ToLower(utsText(u.Machine[:]))
	}
	wsl := strings.Contains(strings.ToLower(s.Kernel), "microsoft") || os.Getenv("WSL_DISTRO_NAME") != ""
	s.WSL = &wsl
	s.Version = OsRelease("/etc/os-release", "/usr/lib/os-release")
	return s
}

func utsText(c []int8) string {
	b := make([]byte, 0, len(c))
	for _, x := range c {
		if x == 0 {
			break
		}
		b = append(b, byte(x))
	}
	return string(b)
}

// OsRelease follows `_os_release`: PRETTY_NAME, otherwise NAME VERSION_ID,
// 60 characters at most; "" if unreadable.
func OsRelease(paths ...string) string {
	for _, c := range paths {
		b, err := os.ReadFile(c)
		if err != nil {
			continue
		}
		fields := map[string]string{}
		for _, l := range strings.Split(strings.ToValidUTF8(string(b), "�"), "\n") {
			k, v, ok := strings.Cut(l, "=")
			if ok {
				fields[strings.TrimSpace(k)] = strings.Trim(strings.Trim(strings.TrimSpace(v), `"`), "'")
			}
		}
		name := fields["PRETTY_NAME"]
		if name == "" {
			var p []string
			for _, x := range []string{fields["NAME"], fields["VERSION_ID"]} {
				if x != "" {
					p = append(p, x)
				}
			}
			name = strings.Join(p, " ")
		}
		if r := []rune(name); len(r) > 60 {
			name = string(r[:60])
		}
		return name
	}
	return ""
}

func (m linux) readStat(pid int) (string, error) {
	b, err := os.ReadFile(m.proc + "/" + strconv.Itoa(pid) + "/stat")
	return string(b), err
}

// ProcessStart: field 22 of /proc/<pid>/stat; "" if the process does not
// exist.
func (m linux) ProcessStart(pid int) (string, error) {
	l, err := m.readStat(pid)
	if err != nil {
		return "", nil
	}
	d, err := StatStart(l)
	if err != nil {
		return "", nil
	}
	return d, nil
}

// ProcessAlive: alive, and the same one if `debut` is given. Never kill
// 0. A zombie is not alive: exited, never reaped, /proc still says it (this
// once made a phantom turn last).
func (m linux) ProcessAlive(pid int, start string) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	l, err := m.readStat(pid)
	if err != nil {
		return false, nil
	}
	if _, c, err := StatFields(l); err == nil && len(c) > 0 && c[0] == "Z" {
		return false, nil
	}
	d, err := StatStart(l)
	if err != nil {
		return false, nil
	}
	return start == "" || start == d, nil
}

func (m linux) Parent(pid int) (int, error) {
	l, err := m.readStat(pid)
	if err != nil {
		return 0, err
	}
	return StatParent(l)
}

func (m linux) CommandLine(pid int) ([]string, error) {
	b, err := os.ReadFile(m.proc + "/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range strings.Split(strings.ToValidUTF8(string(b), "�"), "\x00") {
		if x != "" {
			out = append(out, x)
		}
	}
	return out, nil
}

type flockLock struct{ f *os.File }

func (v *flockLock) Release() error {
	if v.f == nil {
		return nil
	}
	err := v.f.Close()
	v.f = nil
	return err
}

// Lock: non-blocking exclusive flock; the PID is written inside. nil, nil
// if it is already held.
func (linux) Lock(path string) (contract.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return &flockLock{f}, nil
}

// ListenLocal: an AF_UNIX socket (the folder and permissions are set by the
// local server).
func (linux) ListenLocal(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}

// Peer: SO_PEERCRED (standard library).
func (linux) Peer(c net.Conn) (int, int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, 0, contract.NotSupported("peer of a non-Unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var cred *syscall.Ucred
	var errSock error
	if err := raw.Control(func(fd uintptr) {
		cred, errSock = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, 0, err
	}
	if errSock != nil {
		return 0, 0, errSock
	}
	return int(cred.Pid), int(cred.Uid), nil
}

// AllMeans: the means of the browser.
func (linux) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/host.fs.browse": {
		Via: "subfolders of allowed machine roots, symlinks resolved, never outside roots", Reliability: contract.Observed}}
}

// Browse: agora/host.fs.browse.
func (linux) Browse(path string, r *contract.Rules, approved func(string) bool) (*contract.Tree, error) {
	return ListDir(path, r, approved)
}

// BrowseCondition follows `condition_parcourir`.
func (linux) BrowseCondition(r *contract.Rules) string { return browseCondition(r) }
