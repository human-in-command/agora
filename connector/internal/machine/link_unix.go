//go:build !windows

package machine

// Pointer 3 on Unix: `~/.local/bin/agora` (or AGORA_BIN_DIR), a symbolic
// link to the binary. Merged into `contract.Pointer`: before,
// `installation.SetLink` / `RemoveLink` / `VerifyLink` worked outside
// any interface.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/config"
)

// unixLink: implements contract.Pointer; `(linux) InstallPathPointer()` and
// `(darwin) InstallPathPointer()` are in linux.go and darwin.go (a `!windows` file
// cannot name the `darwin` type, which belongs to the darwin build only).
type unixLink struct{}

func agoraBinaryName() string { return "agora" }

// linkDir: the folder of the link on the PATH (AGORA_BIN_DIR, otherwise
// ~/.local/bin).
func linkDir() string {
	if d := config.Read().BinDir; d != "" {
		return d
	}
	return filepath.Join(PersonalFolder(), ".local", "bin")
}

// linkInfo: the link `<folder>/agora` as it is.
type linkInfo struct {
	Path   string
	Target string // what the link targets ("": not a link)
	Exists bool
}

func readAgoraLink() linkInfo {
	l := linkInfo{Path: filepath.Join(linkDir(), agoraBinaryName())}
	if st, err := os.Lstat(l.Path); err == nil {
		l.Exists = true
		if st.Mode()&os.ModeSymlink != 0 {
			l.Target, _ = os.Readlink(l.Path)
		}
	}
	return l
}

// isAgora: a link to an Agora `agora` command (ours, or an older one under
// an `agora` folder) — replaceable; any other program is never touched.
func isAgoraLink(target string) bool {
	base := filepath.Base(target)
	return (base == "agora" || base == "agora.exe") && strings.Contains(filepath.Base(filepath.Dir(target)), "agora") ||
		strings.Contains(target, filepath.Join(".agora", "bin"))
}

func dansPath(d string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == filepath.Clean(d) {
			return true
		}
	}
	return false
}

// Location: where pointer 3 lives, for `agora etat`.
func (unixLink) Location() string { return readAgoraLink().Path }

// Install: `~/.local/bin/agora` → the binary. A link to an Agora agora command
// is replaced; another program is left as is.
func (unixLink) Install(binary string) (string, error) {
	l := readAgoraLink()
	legacy := l.Target
	if l.Exists {
		if l.Target == "" {
			return fmt.Sprintf("link: %s is another program, left untouched", l.Path), nil
		}
		if l.Target == binary {
			return fmt.Sprintf("link: already in place (%s → %s)", l.Path, binary), nil
		}
		if !isAgoraLink(l.Target) {
			return fmt.Sprintf("link: %s points to another program (%s), left untouched", l.Path, l.Target), nil
		}
		if err := os.Remove(l.Path); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return "", err
	}
	if err := os.Symlink(binary, l.Path); err != nil {
		return "", err
	}
	line := fmt.Sprintf("link: %s → %s", l.Path, binary)
	if legacy != "" {
		line += " (replaces " + legacy + ")"
	}
	if !dansPath(filepath.Dir(l.Path)) {
		line += fmt.Sprintf("; %s is not in PATH (the shim adds it to every Claude Code session)", filepath.Dir(l.Path))
	}
	return line, nil
}

// Remove: removes the link if it targets the binary.
func (unixLink) Remove(binary string) (string, error) {
	l := readAgoraLink()
	if l.Exists && l.Target != binary {
		return fmt.Sprintf("link: %s does not point to %s, left untouched", l.Path, binary), nil
	}
	if l.Exists {
		if err := os.Remove(l.Path); err != nil {
			return "", err
		}
	}
	return "link: " + l.Path + " removed", nil
}

// Verify: "" if the link targets the binary.
func (unixLink) Verify(binary string) string {
	l := readAgoraLink()
	if l.Target == binary {
		return ""
	}
	if !l.Exists {
		return l.Path + " missing"
	}
	return fmt.Sprintf("%s points to %q", l.Path, l.Target)
}
