//go:build darwin

package machine

// Pointer 1 on macOS: the launchd agent
// `~/Library/LaunchAgents/org.agora.poste.plist`, loaded by `launchctl
// bootstrap gui/<uid>`.
//
// A merge of the former `contrat.Service`, which returned nothing on macOS
// (`darwin.Service()` nil), and `installation.Service`, which set/removed
// the agent (`installation/service_darwin.go`, before): a single
// implementation, with Start/Restart in addition (not ported before,
// for lack of an implementation to call).

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
)

const tag = "org.agora.poste"

// legacyPlists: detects a possible old `*.agora.plist` plist in
// ~/Library/LaunchAgents/ for transparent migration/cleanup.
func legacyPlists() []string {
	dir := filepath.Join(PersonalFolder(), "Library", "LaunchAgents")
	matches, _ := filepath.Glob(filepath.Join(dir, "*.agora.plist"))
	var out []string
	for _, p := range matches {
		if filepath.Base(p) != tag+".plist" {
			out = append(out, p)
		}
	}
	return out
}

// ErrNoSystemctl: AGORA_SANS_SYSTEMCTL=1, launchctl is not called.
var ErrNoSystemctl = errors.New("launchctl not called (AGORA_SANS_SYSTEMCTL=1)")

type launchd struct{}

func (darwin) Service() contract.Service { return launchd{} }

func (launchd) Path() string {
	return filepath.Join(PersonalFolder(), "Library", "LaunchAgents", tag+".plist")
}

func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func (launchd) Text(binary string) (string, error) {
	journal := filepath.Join(PersonalFolder(), ".agora", "journal", "agora.log")
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Agora: machine service, installed by agora install. -->
<plist version="1.0">
<dict>
  <key>Label</key><string>` + tag + `</string>
  <key>ProgramArguments</key>
  <array><string>` + escapeXML(binary) + `</string><string>connecteur</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardOutPath</key><string>` + escapeXML(journal) + `</string>
  <key>StandardErrorPath</key><string>` + escapeXML(journal) + `</string>
</dict>
</plist>
`, nil
}

func launchctl(args ...string) (string, error) {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func launchdDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func (s launchd) Install(binary, backups string, restart bool) (string, error) {
	domain := launchdDomain()
	for _, old := range legacyPlists() {
		lbl := strings.TrimSuffix(filepath.Base(old), ".plist")
		if !WithoutActivation() {
			_, _ = launchctl("bootout", domain+"/"+lbl)
		}
		_, _ = Backup(old, backups)
		_ = os.Remove(old)
	}
	text, _ := s.Text(binary)
	change, err := writeIfChanged(s.Path(), text, backups, 0o644)
	if err != nil {
		return "", err
	}
	if WithoutActivation() {
		return "service: launchd agent " + s.Path() + " written, not loaded (AGORA_SANS_SYSTEMCTL=1)", nil
	}
	if change || restart {
		_, _ = launchctl("bootout", domain+"/"+tag)
	}
	if out, err := launchctl("bootstrap", domain, s.Path()); err != nil && change {
		return "", fmt.Errorf("launchctl bootstrap : %v (%s)", err, out)
	}
	_, _ = launchctl("kickstart", domain+"/"+tag)
	return "service: launchd agent loaded (" + s.Path() + ")", nil
}

func (s launchd) Remove(backups string) (string, error) {
	removed := false
	for _, old := range legacyPlists() {
		lbl := strings.TrimSuffix(filepath.Base(old), ".plist")
		if !WithoutActivation() {
			_, _ = launchctl("bootout", launchdDomain()+"/"+lbl)
		}
		_, _ = Backup(old, backups)
		if os.Remove(old) == nil {
			removed = true
		}
	}
	if !Exists(s.Path()) {
		if removed {
			return "service: legacy launchd agent removed", nil
		}
		return "service: no launchd agent to remove", nil
	}
	if !WithoutActivation() {
		_, _ = launchctl("bootout", launchdDomain()+"/"+tag)
	}
	if _, err := Backup(s.Path(), backups); err != nil {
		return "", err
	}
	return "service: launchd agent removed", os.Remove(s.Path())
}

// Start: `launchctl kickstart` (no effect if the agent is already
// running).
func (launchd) Start() error {
	if WithoutActivation() {
		return ErrNoSystemctl
	}
	if out, err := launchctl("kickstart", launchdDomain()+"/"+tag); err != nil {
		return fmt.Errorf("launchctl kickstart : %v (%s)", err, out)
	}
	return nil
}

// Restart: `launchctl kickstart -k` (kills then restarts).
func (launchd) Restart() error {
	if WithoutActivation() {
		return ErrNoSystemctl
	}
	if out, err := launchctl("kickstart", "-k", launchdDomain()+"/"+tag); err != nil {
		return fmt.Errorf("launchctl kickstart -k : %v (%s)", err, out)
	}
	return nil
}

func (s launchd) State() string {
	if !Exists(s.Path()) {
		return "service: launchd agent missing"
	}
	return "service : agent launchd " + s.Path()
}

// LogHint: the agent's log file (StandardOutPath/StandardErrorPath,
// Text above); no journald on macOS.
func (darwin) LogHint() string {
	return "journal : " + filepath.Join(PersonalFolder(), ".agora", "journal", "agora.log")
}
