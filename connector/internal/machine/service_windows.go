//go:build windows

package machine

// Pointer 1 on Windows (extracted from windows.go, which mixed the machine
// and this service): the "Agora" scheduled task, run and read by schtasks.
//
// A merge of the former `contrat.Service` (start, state — here) and
// `installation.Service` (setting, removal — formerly in
// `installation/service_windows.go`): a single implementation.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
)

// TaskName: the name of the service's scheduled task.
const TaskName = "Agora"

// taskName: kept for the readability of messages (formerly `installation`).
const taskName = TaskName

type taskService struct{}

func (machineWindows) Service() contract.Service { return taskService{} }

// ErrNoSchtasks: AGORA_SANS_SYSTEMCTL=1, schtasks is not called.
var ErrNoSchtasks = errors.New("schtasks not called (AGORA_SANS_SYSTEMCTL=1)")

// Schtasks: `schtasks <args>`, combined output (without a window).
func Schtasks(args ...string) (string, error) {
	if WithoutActivation() {
		return "", ErrNoSchtasks
	}
	c := exec.Command("schtasks", args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (taskService) Path() string {
	return filepath.Join(PersonalFolder(), ".agora", "agora-tache.xml")
}

// conhost: `%SystemRoot%\System32\conhost.exe` if it exists ("" otherwise:
// direct run).
func conhost() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	p := filepath.Join(root, "System32", "conhost.exe")
	if IsRegularFile(p) {
		return p
	}
	return ""
}

// Text: the XML of the task (text, before UTF-16 encoding).
func (taskService) Text(binary string) (string, error) {
	sid, err := CurrentSID()
	if err != nil {
		return "", fmt.Errorf("unreadable user SID: %v", err)
	}
	return TaskXML(binary, sid, conhost(), filepath.Dir(filepath.Dir(binary))), nil
}

func (t taskService) Install(binary, backups string, restart bool) (string, error) {
	text, err := t.Text(binary)
	if err != nil {
		return "", err
	}
	change, err := writeIfChanged(t.Path(), string(UTF16LE(text)), backups, 0o600)
	if err != nil {
		return "", err
	}
	if WithoutActivation() {
		return "service: task " + t.Path() + " written, not imported (AGORA_SANS_SYSTEMCTL=1)", nil
	}
	if out, err := Schtasks("/Create", "/TN", taskName, "/XML", t.Path(), "/F"); err != nil {
		return "", fmt.Errorf("schtasks /Create : %v (%s)", err, out)
	}
	if change || restart {
		_, _ = Schtasks("/End", "/TN", taskName) // a single instance: the old one first
	}
	// IgnoreNew: no effect if it is already running.
	if out, err := Schtasks("/Run", "/TN", taskName); err != nil {
		return "", fmt.Errorf("schtasks /Run : %v (%s)", err, out)
	}
	return "service: scheduled task \"" + taskName + "\" imported and started (at every logon)", nil
}

func (t taskService) Remove(backups string) (string, error) {
	line := "service: scheduled task removed"
	if !WithoutActivation() {
		_, _ = Schtasks("/End", "/TN", taskName)
		if out, err := Schtasks("/Delete", "/TN", taskName, "/F"); err != nil {
			line = "service: scheduled task missing (" + out + ")"
		}
	}
	if Exists(t.Path()) {
		if _, err := Backup(t.Path(), backups); err != nil {
			return "", err
		}
		_ = os.Remove(t.Path())
	}
	return line, nil
}

// Start: `schtasks /Run /TN Agora`.
func (taskService) Start() error {
	if out, err := Schtasks("/Run", "/TN", TaskName); err != nil {
		return fmt.Errorf("schtasks /Run /TN %s: %v (%s)", TaskName, err, out)
	}
	return nil
}

// Restart: /End then /Run.
func (s taskService) Restart() error {
	_, _ = Schtasks("/End", "/TN", TaskName)
	return s.Start()
}

// State: the status of the task (Running, Ready…), read as CSV.
func (taskService) State() string {
	if WithoutActivation() {
		return "service: scheduled task (status not read, AGORA_SANS_SYSTEMCTL=1)"
	}
	out, err := Schtasks("/Query", "/TN", taskName, "/FO", "CSV", "/NH")
	if err != nil {
		return "service: scheduled task \"" + taskName + "\" missing"
	}
	status := TaskStatus(out)
	if status == "" {
		status = "unreadable status"
	}
	return "service: scheduled task \"" + taskName + "\" — " + status
}
