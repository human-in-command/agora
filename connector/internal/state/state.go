// Package state carries the single folder of the machine, `~/.agora/`: its
// paths, identical on the three systems, and their checks. Only the paths
// here: nothing is created (the folder is set up by `agora installer`).
package state

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"agora/connector/internal/machine"
)

// MaxSocket: maximum length of the path of an AF_UNIX socket (macOS: 104
// bytes, sun_path; Linux: 108). Beyond it, we refuse to start, with no
// fallback elsewhere.
func MaxSocket(goos string) int {
	switch goos {
	case "darwin", "freebsd", "openbsd", "netbsd":
		return 104
	default:
		return 108
	}
}

// Paths: the content of the single folder.
type Paths struct {
	Folder     string // ~/.agora (0700)
	Bin        string // bin/
	Binary     string // bin/agora (agora.exe on Windows)
	Previous   string // bin/agora.precedent
	New        string // bin/agora.nouveau (update in progress)
	Token       string // token (0600), never displayed
	LegacyToken string // jeton (legacy path, read as fallback for existing machines)
	Config     string // config.json
	Run        string // run/
	Socket     string // run/agora.sock (0600)
	State      string // etat/
	Deliveries string // etat/livraisons.json (0600)
	Off        string // etat/off/
	Update     string // etat/maj.json
	Lock       string // etat/connecteur.lock (single instance of the service)
	French     string // etat/french_aliases.json (use of the French command words)
	Journal    string // journal/agora.log
	Backups    string // sauvegardes/
}

// For: the paths under a given home directory, for a given system.
func For(home, goos string) Paths {
	d := filepath.Join(home, ".agora")
	exe := "agora"
	if goos == "windows" {
		exe = "agora.exe"
	}
	bin := filepath.Join(d, "bin")
	return Paths{
		Folder:     d,
		Bin:        bin,
		Binary:     filepath.Join(bin, exe),
		Previous:   filepath.Join(bin, exe+".precedent"),
		New:        filepath.Join(bin, exe+".nouveau"),
		Token:       filepath.Join(d, "token"),
		LegacyToken: filepath.Join(d, "jeton"),
		Config:     filepath.Join(d, "config.json"),
		Run:        filepath.Join(d, "run"),
		Socket:     filepath.Join(d, "run", "agora.sock"),
		State:      filepath.Join(d, "etat"),
		Deliveries: filepath.Join(d, "etat", "livraisons.json"),
		Off:        filepath.Join(d, "etat", "off"),
		Update:     filepath.Join(d, "etat", "maj.json"),
		Lock:       filepath.Join(d, "etat", "connecteur.lock"),
		French:     filepath.Join(d, "etat", "french_aliases.json"),
		Journal:    filepath.Join(d, "journal", "agora.log"),
		Backups:    filepath.Join(d, "sauvegardes"),
	}
}

// Here: the paths of the current user.
func Here() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	return For(home, runtime.GOOS), nil
}

// ErrSocketTooLong: the socket path exceeds the system limit.
var ErrSocketTooLong = errors.New("socket path too long for this platform")

// CheckSocket: does the socket path fit in sun_path?
func (c Paths) CheckSocket(goos string) error {
	if len(c.Socket) >= MaxSocket(goos) {
		return ErrSocketTooLong
	}
	return nil
}

// Present: does the folder exist?
func (c Paths) Present() bool {
	st, err := os.Stat(c.Folder)
	return err == nil && st.IsDir()
}

// ExistingToken returns the token path to read: ~/.agora/token when present,
// falling back transparently to legacy ~/.agora/jeton for machines enrolled
// before the rename, otherwise ~/.agora/token.
func (c Paths) ExistingToken() string {
	if machine.Exists(c.Token) {
		return c.Token
	}
	if c.LegacyToken != "" && machine.Exists(c.LegacyToken) {
		return c.LegacyToken
	}
	return c.Token
}

// StateDir: where the service and the hook shim keep their delivery
// locks, the ZCode watch commands and the wake-up counter — ~/.agora/etat.
func StateDir() string {
	c, err := Here()
	if err != nil {
		return filepath.Join(os.TempDir(), "agora-etat")
	}
	return c.State
}

var reSafe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// Safe: a safe file name (`re.sub(r"[^A-Za-z0-9._-]", "_", nom)`). It lives
// in `state`, a leaf package that `delivery` (which keeps an alias) and
// `internal/shim` can both import without a cycle (`internal/shim` already
// imports `internal/delivery` for other hook shim signals; `delivery`
// cannot import `internal/shim` back).
func Safe(name string) string { return reSafe.ReplaceAllString(name, "_") }

// OffDir: where `agora off` puts its unsubscription marks.
func OffDir() string { return filepath.Join(machine.Expand(StateDir()), "off") }

// Unsubscribed follows `desabonne`: did `agora off` remember an unsubscription
// for this session key?
func Unsubscribed(key string) bool {
	if key == "" {
		return false
	}
	return machine.IsRegularFile(filepath.Join(OffDir(), Safe(key)))
}
