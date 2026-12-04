package machine

import (
	"encoding/xml"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWindowsName(t *testing.T) {
	cases := map[[3]uint32]string{
		{10, 0, 19045}: "Windows 10 (build 19045)",
		{10, 0, 17134}: "Windows 10 (build 17134)", // 1803: the first with AF_UNIX
		{10, 0, 22000}: "Windows 11 (build 22000)",
		{10, 0, 26100}: "Windows 11 (build 26100)",
		{6, 3, 9600}:   "Windows 6.3 (build 9600)",
	}
	for v, expected := range cases {
		if n := WindowsName(v[0], v[1], v[2]); n != expected {
			t.Errorf("%v : %q, attendu %q", v, n, expected)
		}
	}
}

func TestMachineArch(t *testing.T) {
	if MachineArch(0x8664) != "amd64" || MachineArch(0xAA64) != "arm64" || MachineArch(0x1234) != "" {
		t.Fatal("architectures mal nommées")
	}
}

func TestPlausibleParent(t *testing.T) {
	if !PlausibleParent(100, 200) || !PlausibleParent(200, 200) {
		t.Fatal("un parent né avant (ou en même temps) est plausible")
	}
	if PlausibleParent(201, 200) { // proof by the negative: reused PID
		t.Fatal("un parent né après l'enfant est un PID réutilisé")
	}
}

func TestTaskStatus(t *testing.T) {
	for output, expected := range map[string]string{
		`"\Agora","N/A","Running"` + "\r\n":                      "Running",
		`"\Agora","03/10/2026 08:00:00","Prêt"`:                  "Prêt",
		`"\Agora","N/A","En cours d'exécution"`:                  "En cours d'exécution",
		"ERREUR : le système ne trouve pas le fichier spécifié.": "",
		"": "",
	} {
		if s := TaskStatus(output); s != expected {
			t.Errorf("%q : %q, attendu %q", output, s, expected)
		}
	}
}

// The scheduled task: well-formed XML, trigger and principal for the user,
// without elevation, one instance, restart on failure, and the command
// escaped.
func TestTaskXML(t *testing.T) {
	bin := `C:\Users\R&D <x>\.agora\bin\agora.exe`
	sid := "S-1-5-21-1111-2222-3333-1001"
	x := TaskXML(bin, sid, `C:\Windows\System32\conhost.exe`, `C:\Users\R&D <x>\.agora`)
	var task struct {
		XMLName  xml.Name `xml:"Task"`
		Triggers struct {
			Logon struct {
				Enabled bool   `xml:"Enabled"`
				UserID  string `xml:"UserId"`
			} `xml:"LogonTrigger"`
		} `xml:"Triggers"`
		Main struct {
			UserID    string `xml:"UserId"`
			LogonType string `xml:"LogonType"`
			RunLevel  string `xml:"RunLevel"`
		} `xml:"Principals>Principal"`
		Settings struct {
			Multiple string `xml:"MultipleInstancesPolicy"`
			Limit    string `xml:"ExecutionTimeLimit"`
			Battery  bool   `xml:"DisallowStartIfOnBatteries"`
			Restart  struct {
				Interval string `xml:"Interval"`
				Count    int    `xml:"Count"`
			} `xml:"RestartOnFailure"`
		} `xml:"Settings"`
		Exec struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
			Folder    string `xml:"WorkingDirectory"`
		} `xml:"Actions>Exec"`
	}
	// encoding/xml refuses "UTF-16" without a charset reader: the text is in
	// Go (UTF-8), only the written file is in UTF-16.
	if err := xml.Unmarshal([]byte(strings.Replace(x, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)), &task); err != nil {
		t.Fatalf("XML mal formé : %v\n%s", err, x)
	}
	if !task.Triggers.Logon.Enabled || task.Triggers.Logon.UserID != sid || task.Main.UserID != sid {
		t.Errorf("ouverture de session de l'utilisateur attendue : %+v %+v", task.Triggers, task.Main)
	}
	if task.Main.LogonType != "InteractiveToken" || task.Main.RunLevel != "LeastPrivilege" {
		t.Errorf("jeton interactif sans élévation attendu : %+v", task.Main)
	}
	if task.Settings.Multiple != "IgnoreNew" || task.Settings.Limit != "PT0S" || task.Settings.Battery {
		t.Errorf("réglages : %+v", task.Settings)
	}
	if task.Settings.Restart.Interval != "PT1M" || task.Settings.Restart.Count < 1 {
		t.Errorf("relance sur échec : %+v", task.Settings.Restart)
	}
	if task.Exec.Command != `C:\Windows\System32\conhost.exe` ||
		task.Exec.Arguments != `--headless "`+bin+`" connecteur --journal` ||
		task.Exec.Folder != `C:\Users\R&D <x>\.agora` {
		t.Errorf("action : %+v", task.Exec)
	}
	// Without conhost: the binary directly.
	if !strings.Contains(TaskXML(`C:\a\agora.exe`, sid, "", ""), `<Command>C:\a\agora.exe</Command>`) {
		t.Error("lancement direct attendu sans conhost")
	}
	// Without SID: no UserId (proof by the negative of the nominal case).
	if strings.Contains(TaskXML(`C:\a\agora.exe`, "", "", ""), "UserId") {
		t.Error("UserId sans SID")
	}
}

func TestUTF16LE(t *testing.T) {
	b := UTF16LE("é\nx\r\n")
	if b[0] != 0xFF || b[1] != 0xFE {
		t.Fatal("BOM UTF-16LE absent")
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 2; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	if s := string(utf16.Decode(u)); s != "é\r\nx\r\n" {
		t.Fatalf("relu : %q (CRLF attendus, sans doubler)", s)
	}
}

func TestUserPath(t *testing.T) {
	profile := `C:\Users\clara`
	bin := `C:\Users\clara\.agora\bin`
	// Added at the end, other entries and variables kept.
	v, ch := AddToPath(`%USERPROFILE%\AppData\Local\Microsoft\WindowsApps;C:\outils;`, bin, profile)
	if !ch || v != `%USERPROFILE%\AppData\Local\Microsoft\WindowsApps;C:\outils;`+bin {
		t.Fatalf("ajout : %q", v)
	}
	// Idempotent, whatever the form already present.
	for _, already := range []string{bin, strings.ToUpper(bin) + `\`, `%userprofile%\.agora\bin`, `"C:/Users/clara/.agora/bin"`} {
		if v2, ch := AddToPath(`C:\outils;`+already, bin, profile); ch || v2 != `C:\outils;`+already {
			t.Errorf("%s déjà présent : réécrit en %q", already, v2)
		}
	}
	// Empty value.
	if v, ch := AddToPath("", bin, profile); !ch || v != bin {
		t.Errorf("Path vide : %q", v)
	}
	// Removal: all forms, the rest intact.
	v, ch = RemoveFromPath(`C:\outils;`+bin+`;%USERPROFILE%\.agora\bin\;C:\autre`, bin, profile)
	if !ch || v != `C:\outils;C:\autre` {
		t.Errorf("retrait : %q", v)
	}
	// Proof by the negative: a neighbouring folder is never taken for ours.
	for _, neighbor := range []string{`C:\Users\clara\.agora\bin2`, `C:\Users\clara\.agora`, `D:\Users\clara\.agora\bin`} {
		if EntryPresent(neighbor, bin, profile) {
			t.Errorf("%s pris pour %s", neighbor, bin)
		}
		if _, ch := RemoveFromPath(neighbor, bin, profile); ch {
			t.Errorf("%s retiré à tort", neighbor)
		}
	}
}

func TestDeferredErasureLine(t *testing.T) {
	l := DeferredErasureLine(`C:\Windows\System32\cmd.exe`, `C:\Users\Clara M\.agora\bin`)
	if l != `"C:\Windows\System32\cmd.exe" /d /c ping -n 4 127.0.0.1 >nul & rmdir /s /q "C:\Users\Clara M\.agora\bin"` {
		t.Fatalf("ligne : %s", l)
	}
}
