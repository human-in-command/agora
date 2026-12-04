//go:build linux

package machine

// Pointer 1 on Linux: the systemd user unit `agora.service`. A merge of the
// former `contrat.Service` (start, state — here) and `installation.Service`
// (setting, removal, with backup — formerly in
// `installation/service_linux.go`): a single implementation.
//
// AGORA_SANS_SYSTEMCTL=1: no call to systemctl (trials in a temporary HOME);
// each start/restart call returns ErrNoSystemctl, setting/removal only
// write the file.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// SystemdUnit: the name of the service's user unit.
const SystemdUnit = "agora.service"

type systemdService struct{}

func (linux) Service() contract.Service { return systemdService{} }

// ErrNoSystemctl: AGORA_SANS_SYSTEMCTL=1, systemctl is not called.
var ErrNoSystemctl = errors.New("systemctl not called (AGORA_SANS_SYSTEMCTL=1)")

// NoSystemctl: do the trials ask never to call systemctl?
func NoSystemctl() bool { return WithoutActivation() }

// Systemctl: `systemctl --user <args>`, combined output.
func Systemctl(args ...string) (string, error) { return systemctl(args...) }

func systemctl(args ...string) (string, error) {
	if NoSystemctl() {
		return "", ErrNoSystemctl
	}
	exe, err := exec.LookPath("systemctl")
	if err != nil {
		return "", err
	}
	cmd, end := CommandWithTimeout(20*time.Second, exe, append([]string{"--user"}, args...)...)
	defer end()
	env := os.Environ()
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		if run := fmt.Sprintf("/run/user/%d", os.Getuid()); IsDir(run) {
			env = append(env, "XDG_RUNTIME_DIR="+run)
		}
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Start: `systemctl --user start agora.service`.
func (systemdService) Start() error {
	out, err := systemctl("start", SystemdUnit)
	if err != nil {
		return fmt.Errorf("systemctl --user start %s : %v (%s)", SystemdUnit, err, out)
	}
	return nil
}

// Restart: `systemctl --user restart agora.service`.
func (systemdService) Restart() error {
	out, err := systemctl("restart", SystemdUnit)
	if err != nil {
		return fmt.Errorf("systemctl --user restart %s : %v (%s)", SystemdUnit, err, out)
	}
	return nil
}

var reUnitSafe = regexp.MustCompile(`^[A-Za-z0-9/._+@:~-]+$`)

// homeRelative: `%h/…` if `p` is under the home directory (systemd unit).
func homeRelative(p, home string) string {
	h := strings.TrimRight(home, "/")
	if h != "" && strings.HasPrefix(p, h+"/") {
		return "%h/" + strings.TrimPrefix(p, h+"/")
	}
	return p
}

func systemdConfigDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return x
	}
	return filepath.Join(PersonalFolder(), ".config")
}

func (systemd systemdService) Path() string {
	return filepath.Join(systemdConfigDir(), "systemd", "user", SystemdUnit)
}

// Text: the unit, with the rollback of an update that does not start:
// ExecStopPost runs the PREVIOUS version, known good, which counts the crash
// and restores that binary if needed.
func (systemdService) Text(binary string) (string, error) {
	h := PersonalFolder()
	bin := homeRelative(binary, h)
	prev := homeRelative(filepath.Join(filepath.Dir(binary), filepath.Base(binary)+".precedent"), h)
	for _, v := range []string{binary, h} {
		if !reUnitSafe.MatchString(v) {
			return "", fmt.Errorf("path requires escaping in systemd unit (space, %%, quote): %q", v)
		}
	}
	return strings.Join([]string{
		"# Agora: machine service — USER systemd unit,",
		"# installed by `agora install`. Log: journalctl --user -u agora -f",
		"# Stop it: systemctl --user disable --now agora (sessions are no longer served).",
		"",
		"[Unit]",
		"Description=Agora: machine service (sessions, delivery, capabilities)",
		"After=network-online.target",
		"",
		"[Service]",
		"Type=simple",
		"Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin",
		"ExecStart=" + bin + " connecteur",
		"ExecStopPost=-/bin/sh -c '[ -x " + prev + " ] && exec " + prev + " mettre-a-jour --apres-arret; exit 0'",
		"Restart=always",
		"RestartSec=10",
		"",
		"[Install]",
		"WantedBy=default.target",
		"",
	}, "\n"), nil
}

func (s systemdService) Install(binary, backups string, restart bool) (string, error) {
	text, err := s.Text(binary)
	if err != nil {
		return "", err
	}
	change, err := writeIfChanged(s.Path(), text, backups, 0o644)
	if err != nil {
		return "", err
	}
	currentState := "already in place"
	if change {
		currentState = "written"
	}
	if WithoutActivation() {
		return fmt.Sprintf("service: unit %s %s, not enabled (AGORA_SANS_SYSTEMCTL=1)", s.Path(), currentState), nil
	}
	if change {
		if out, err := Systemctl("daemon-reload"); err != nil {
			return "", fmt.Errorf("systemctl --user daemon-reload: %v (%s)", err, out)
		}
	}
	if out, err := Systemctl("enable", SystemdUnit); err != nil {
		return "", fmt.Errorf("systemctl --user enable %s: %v (%s)", SystemdUnit, err, out)
	}
	verb := "start"
	if active, _ := Systemctl("is-active", SystemdUnit); (change || restart) && active == "active" {
		verb = "restart"
	}
	if out, err := Systemctl(verb, SystemdUnit); err != nil {
		return "", fmt.Errorf("systemctl --user %s %s: %v (%s)", verb, SystemdUnit, err, out)
	}
	l := fmt.Sprintf("service: unit %s %s, enabled", s.Path(), currentState)
	if verb == "restart" {
		l += ", restarted"
	}
	if u := os.Getenv("USER"); u != "" && !Exists("/var/lib/systemd/linger/"+u) {
		l += " (linger inactive: service stops on last logout; run loginctl enable-linger to keep it running)"
	}
	return l, nil
}

func (s systemdService) Remove(backups string) (string, error) {
	if !Exists(s.Path()) {
		return "service: no unit to remove", nil
	}
	if !WithoutActivation() {
		_, _ = Systemctl("disable", "--now", SystemdUnit)
	}
	if _, err := Backup(s.Path(), backups); err != nil {
		return "", err
	}
	if err := os.Remove(s.Path()); err != nil {
		return "", err
	}
	if WithoutActivation() {
		return fmt.Sprintf("service: unit %s removed, not disabled (AGORA_SANS_SYSTEMCTL=1)", s.Path()), nil
	}
	_, _ = Systemctl("daemon-reload")
	return fmt.Sprintf("service: stopped, disabled, unit %s removed", s.Path()), nil
}

func (s systemdService) State() string {
	if !Exists(s.Path()) {
		return "service: unit missing (" + s.Path() + ")"
	}
	if WithoutActivation() {
		return "service: unit " + s.Path() + " (status not read: AGORA_SANS_SYSTEMCTL=1)"
	}
	a, _ := Systemctl("is-active", SystemdUnit)
	e, _ := Systemctl("is-enabled", SystemdUnit)
	return fmt.Sprintf("service: %s, %s (%s)", a, e, s.Path())
}

// indiceJournal: where to read the service log (agora etat, "connecteur
// injoignable" messages).
func (linux) LogHint() string { return "journalctl --user -u agora -n 30" }
