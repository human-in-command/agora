// The machine: its interface and its neighbours (System, Rules, Lock,
// Service, Pointer, the tree).
package contract

import "net"

// System describes the machine (`systeme_du_poste`): os, version
// (distribution), kernel, arch (the kernel's: x86_64), wsl. The Python added
// its own version (`python`) to it: irrelevant here. Empty fields are
// omitted.
type System struct {
	OS      string // linux, darwin, windows
	Arch    string
	Version string
	Kernel  string
	WSL     *bool // Linux only
}

// Rules: the rules of discovery and of the browser (`conf_decouverte`,
// completed by `regles_effectives`). nil: "decouverte": false.
type Rules struct {
	Roots        []string // the roots in use (confirmed by the owner)
	DefaultRoots bool
	Depth        int
	Exclusions   []string
	Hidden       bool
	Sessions     bool
	EveryS       float64
	// Set by regles_effectives:
	Candidates []string
	ToConfirm  []string
	Excluded   []string
}

// Lock: a file lock (flock / LockFileEx), released by Release.
type Lock interface{ Release() error }

// Service: pointer 1 (systemd, launchd, scheduled task). A merge of the
// former `contrat.Service` (start, state, idle) and `installation.Service`
// (setting and removal, with backup): a single interface, a single
// implementation per system, in `machine`.
type Service interface {
	Path() string                       // where the pointer lives, for `agora etat`
	Text(binary string) (string, error) // the declaration (unit, plist, XML…)
	Install(binary, backups string, relaunch bool) (row string, err error)
	Remove(backups string) (row string, err error)
	Start() error   // the hook shim: the silent service, started once
	Restart() error // after an update of the binary
	State() string  // one line (never an error: it is in the text)
}

// Pointer: a checkable pointer (the PATH — pointer 3). Before, the
// interface had no implementation: the PATH was set by
// `installation.SetLink`/`RemoveLink`/`VerifyLink`, outside any
// interface.
type Pointer interface {
	Location() string                              // where the pointer lives, for `agora etat`
	Install(target string) (row string, err error) // `cible`: the targeted binary
	Verify(target string) (reason string)          // "": in place
	Remove(target string) (row string, err error)
}

// Machine: the primitives of the system. A missing primitive returns an
// ErrNotSupported error (`NonImplemente` in Python).
//
// - ProcessAlive: alive, and the same one if `debut` is given (never kill 0);
// - ProcessStart: "" and nil if the process does not exist;
// - Lock: nil, nil if another one already holds it.
type Machine interface {
	Name() string // linux, darwin, windows (the name in the reasons)
	System() System
	ProcessAlive(pid int, start string) (bool, error)
	Parent(pid int) (int, error)
	ProcessStart(pid int) (string, error)
	CommandLine(pid int) ([]string, error)
	Lock(path string) (Lock, error)
	ListenLocal(path string) (net.Listener, error)
	Peer(c net.Conn) (pid, uid int, err error)
	Service() Service
	PointerPath() Pointer
	// LogHint: where to read the service log, specific to the system
	// (systemd, launchd, or the log file on Windows) — for the messages
	// shown to the user (`agora etat`, "connecteur injoignable").
	LogHint() string

	// The following capabilities replace a hardcoded comparison on the
	// system name: each one says what the machine can do or how to query it,
	// never "if Name() == …".

	// ACLProtection: is the single folder protected by an ACL (Windows)
	// rather than by POSIX permissions (0700/0600)?
	ACLProtection() bool
	// GraphicalDisplay: is there a graphical display here, to open a
	// browser (outside SSH, checked separately)? On Linux, deduced from
	// DISPLAY/WAYLAND_DISPLAY (no other way without a subprocess);
	// elsewhere, a graphical session is assumed.
	GraphicalDisplay() bool
	// ReliableHomeVariable: does HOME designate the home directory on this
	// machine? False on Windows (a Git Bash HOME is not %USERPROFILE%):
	// `os.UserHomeDir()` then serves as a fallback.
	ReliableHomeVariable() bool
	// SystemErrorName: the `type(e).__name__` Python would raise for this
	// native system error code (Win32/Winsock on Windows); "" if the machine
	// has no particular table (the POSIX errno code is enough).
	SystemErrorName(code uintptr) string
	// DetachedLaunchProven: has the spawn of a detached process
	// (LancerDetache) been proven on this machine for a tool that depends on
	// it (ZCode: tried on Linux, then on Windows)? Distinct from the
	// primitive itself (also ported on Windows): a usage restriction, not a
	// technical absence.
	DetachedLaunchProven() bool
}

// DirEntry: a subfolder listed by Browse. ToApprove only makes
// sense if WithToApprove (an approval judge was given to Browse;
// otherwise the field is not declared to Agora).
type DirEntry struct {
	Name          string
	Path          string
	Repository    bool
	ToApprove     bool
	WithToApprove bool
}

// Tree: the result of Browse (agora/host.fs.browse), named rather than
// set by hand in a `*pyjson.Object`; the edge (`connector`) serializes it.
// Path "": the roots (no current folder); Parent "": none (already at a
// root, or at the roots). ToApprove only makes sense if WithToApprove (an
// approval judge was given to Browse AND there is a current folder;
// otherwise the field is not declared to Agora).
type Tree struct {
	Path          string
	Parent        string
	Entries       []DirEntry
	Truncate      bool
	Repository    bool
	ToApprove     bool
	WithToApprove bool
}

// Browses: agora/host.fs.browse (machine level). `approuve`: nil if the
// tool has no notion of approving a folder.
type Browses interface {
	Browse(path string, rules *Rules, approved func(string) bool) (*Tree, error)
	BrowseCondition(rules *Rules) string
}
