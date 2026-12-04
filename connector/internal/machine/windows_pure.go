package machine

// Pure logic of the Windows adapter (windows.go), without system calls:
// compiled everywhere, and tested on Linux.

import (
	"encoding/csv"
	"fmt"
	"strings"
	"unicode/utf16"
)

// WindowsName: "Windows 11 (build 22631)"; Windows 11 keeps version number
// 10.0, only the build tells it apart (22000 and later).
func WindowsName(major, minor, build uint32) string {
	switch {
	case major == 10 && minor == 0 && build >= 22000:
		return fmt.Sprintf("Windows 11 (build %d)", build)
	case major == 10 && minor == 0:
		return fmt.Sprintf("Windows 10 (build %d)", build)
	default:
		return fmt.Sprintf("Windows %d.%d (build %d)", major, minor, build)
	}
}

// MachineArch: the architecture of an IMAGE_FILE_MACHINE_*
// (IsWow64Process2), under its GOARCH name; "" if unknown.
func MachineArch(m uint16) string {
	switch m {
	case 0x8664:
		return "amd64"
	case 0xAA64:
		return "arm64"
	case 0x014c:
		return "386"
	case 0x01c4:
		return "arm"
	}
	return ""
}

// PlausibleParent: a parent born after the child is a reused PID (FILETIME
// creation times; equal: plausible).
func PlausibleParent(parentStart, childStart uint64) bool { return parentStart <= childStart }

// TaskStatus: the status (3rd column) of `schtasks /Query /FO CSV /NH`, as
// Windows writes it in its language ("Running", "En cours d'exécution",
// "Prêt"…); "" if unreadable.
func TaskStatus(output string) string {
	r := csv.NewReader(strings.NewReader(strings.TrimSpace(output)))
	r.FieldsPerRecord = -1
	l, err := r.Read()
	if err != nil || len(l) < 3 {
		return ""
	}
	return strings.TrimSpace(l[2])
}

// -- pointer 1 (formerly internal/installation/windows_pur.go) -----------

// XMLEscape: the text of an XML element.
func XMLEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}

// TaskXML: the "Agora" scheduled task, in the Task Scheduler 1.3 schema
// (Windows 7 and later).
//   - at the logon of THIS user (`sid`): without `UserId`, a logon trigger applies to any user and requires the administrator;
//   - interactive token, limited rights: no elevation, the task runs in the user's session (it sees their processes and Claude Code's pipes);
//   - a single instance (IgnoreNew), without duration limit, even on battery; restart on failure every minute;
//   - run by `conhost.exe --headless`: a console program run by the Scheduler would open a window (or a Windows Terminal tab) at each logon;
//   - `--journal`: the service log in ~/.agora/journal/agora.log.
//
// Empty `conhost`: the binary is run directly (visible window).
func TaskXML(binary, sid, conhost, folder string) string {
	command, arguments := binary, "connecteur --journal"
	if conhost != "" {
		command, arguments = conhost, `--headless "`+binary+`" connecteur --journal`
	}
	user := ""
	if sid != "" {
		user = "\n      <UserId>" + XMLEscape(sid) + "</UserId>"
	}
	work := ""
	if folder != "" {
		work = "\n      <WorkingDirectory>" + XMLEscape(folder) + "</WorkingDirectory>"
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.3" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Agora: machine service (agora connecteur), installed by agora install.</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>` + user + `
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">` + user + `
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + XMLEscape(command) + `</Command>
      <Arguments>` + XMLEscape(arguments) + `</Arguments>` + work + `
    </Exec>
  </Actions>
</Task>
`
}

// UTF16LE: the text in little-endian UTF-16 with BOM, CRLF line endings (the
// encoding `schtasks /Create /XML` expects, and which the XML declares).
func UTF16LE(s string) []byte {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	u := utf16.Encode([]rune(s))
	out := make([]byte, 2, 2+2*len(u))
	out[0], out[1] = 0xFF, 0xFE
	for _, c := range u {
		out = append(out, byte(c), byte(c>>8))
	}
	return out
}

// -- pointer 3: the user Path (HKCU\Environment, value "Path") -----------

// normalizePathEntry: a comparable Path entry (case ignored, without final
// separator, %USERPROFILE% expanded with `profil`).
func normalizePathEntry(e, profile string) string {
	e = strings.TrimSpace(strings.Trim(strings.TrimSpace(e), `"`))
	const variable = "%USERPROFILE%"
	if profile != "" && len(e) >= len(variable) && strings.EqualFold(e[:len(variable)], variable) {
		e = profile + e[len(variable):]
	}
	e = strings.ReplaceAll(e, "/", `\`)
	return strings.ToLower(strings.TrimRight(e, `\`))
}

func pathEntries(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(value, ";")
}

// EntryPresent: is `dossier` in the Path value?
func EntryPresent(value, folder, profile string) bool {
	target := normalizePathEntry(folder, profile)
	for _, e := range pathEntries(value) {
		if e != "" && normalizePathEntry(e, profile) == target {
			return true
		}
	}
	return false
}

// AddToPath: the value with `dossier` added at the end (nothing if it is
// already there); true if it changes. The other entries are kept as they
// are, variables included.
func AddToPath(value, folder, profile string) (string, bool) {
	if EntryPresent(value, folder, profile) {
		return value, false
	}
	v := strings.TrimRight(value, ";")
	if v == "" {
		return folder, true
	}
	return v + ";" + folder, true
}

// RemoveFromPath: the value without `dossier` (all its occurrences, in
// whatever form); true if it changes.
func RemoveFromPath(value, folder, profile string) (string, bool) {
	target := normalizePathEntry(folder, profile)
	var guard []string
	change := false
	for _, e := range pathEntries(value) {
		if e != "" && normalizePathEntry(e, profile) == target {
			change = true
			continue
		}
		guard = append(guard, e)
	}
	if !change {
		return value, false
	}
	return strings.Join(guard, ";"), true
}

// DeferredErasureLine: the `cmd.exe` command line that waits about 3 s
// (ping, without a console to read) then erases `dossier`.
func DeferredErasureLine(cmd, folder string) string {
	return `"` + cmd + `" /d /c ping -n 4 127.0.0.1 >nul & rmdir /s /q "` + folder + `"`
}
