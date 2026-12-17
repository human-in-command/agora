package zcode

// detection and spawn line on Windows — never the real binary, only test files and
// pure functions.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// windowsTrialMachine: a machine that says "windows" (Binary and the conditions
// depend on it through Name()).
type windowsTrialMachine struct {
	contract.Machine
	proven bool
}

func (m *windowsTrialMachine) Name() string               { return "windows" }
func (m *windowsTrialMachine) DetachedLaunchProven() bool { return m.proven }

// trialZCode: a ZCode with only detection plugged in.
func trialZCode(t *testing.T, m contract.Machine, binary string) *ZCode {
	t.Helper()
	conf := pyjson.New()
	if binary != "" {
		conf.Set("binaire", binary)
	}
	return New(m, conf, nil)
}

// Binary(): on Windows, the x bit does not exist — the extension decides (.exe,
// .cmd); elsewhere, the x bit stays required (ported from claude).
func TestConfiguredBinaryWindows(t *testing.T) {
	d := t.TempDir()
	exe := filepath.Join(d, "ZCode.exe")
	cmd := filepath.Join(d, "zcode.cmd")
	bare := filepath.Join(d, "zcode")
	for _, p := range []string{exe, cmd, bare} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil { // no x bit
			t.Fatal(err)
		}
	}
	for _, cases := range []struct {
		path, expected string
	}{
		{exe, exe},
		{cmd, cmd},
		{bare, ""},
		{filepath.Join(d, "absent.exe"), ""},
	} {
		if had := trialZCode(t, &windowsTrialMachine{}, cases.path).Binary(); had != cases.expected {
			t.Errorf("Binaire(%s) sous windows : %q, attendu %q", cases.path, had, cases.expected)
		}
	}
	// On Linux, the x bit decides: without it, refusal; with it, accepted even without
	// an extension.
	if had := trialZCode(t, &simulatedMachine{}, bare).Binary(); had != "" {
		t.Errorf("Binaire(%s) sous linux sans bit x : %q, attendu \"\"", bare, had)
	}
	if err := os.Chmod(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if had := trialZCode(t, &simulatedMachine{}, bare).Binary(); had != bare {
		t.Errorf("Binaire(%s) sous linux avec bit x : %q, attendu %q", bare, had, bare)
	}
}

// appCandidates: where the app can be found outside the PATH.
func TestAppCandidates(t *testing.T) {
	if had := appCandidates("windows", `C:\Users\l\AppData\Local`); len(had) != 1 ||
		had[0] != `C:\Users\l\AppData\Local\Programs\ZCode\ZCode.exe` {
		t.Errorf("candidats windows : %v", had)
	}
	if had := appCandidates("windows", ""); had != nil {
		t.Errorf("candidats windows sans LOCALAPPDATA : %v", had)
	}
	if had := appCandidates("linux", ""); len(had) != 1 || had[0] != "/opt/ZCode/zcode" {
		t.Errorf("candidats linux : %v", had)
	}
	if had := appCandidates("darwin", ""); had != nil {
		t.Errorf("candidats darwin (non mesurés) : %v", had)
	}
}

// cliLine: the embedded app takes its script first; a configured .cmd/.bat goes
// through cmd.exe (CreateProcess does not run scripts); a direct CLI goes as is.
func TestCLILine(t *testing.T) {
	for _, cases := range []struct {
		binary, script, goos string
		expected             []string
	}{
		{`C:\P\ZCode.exe`, `C:\P\resources\glm\zcode.cjs`, "windows",
			[]string{`C:\P\ZCode.exe`, `C:\P\resources\glm\zcode.cjs`}},
		{`C:\z\zcode.cmd`, "", "windows", []string{"cmd.exe", "/c", `C:\z\zcode.cmd`}},
		{`C:\z\zcode.bat`, "", "windows", []string{"cmd.exe", "/c", `C:\z\zcode.bat`}},
		{`C:\z\zcode.exe`, "", "windows", []string{`C:\z\zcode.exe`}},
		{"/opt/ZCode/zcode", "/opt/ZCode/resources/glm/zcode.cjs", "linux",
			[]string{"/opt/ZCode/zcode", "/opt/ZCode/resources/glm/zcode.cjs"}},
		{"/home/alice/.local/bin/zcode", "", "linux", []string{"/home/alice/.local/bin/zcode"}},
	} {
		had := cliLine(cases.binary, cases.script, cases.goos)
		if strings.Join(had, " ") != strings.Join(cases.expected, " ") {
			t.Errorf("ligneCLI(%q, %q, %s) : %v, attendu %v", cases.binary, cases.script, cases.goos, had, cases.expected)
		}
	}
}

// scriptCLI: the CLI script next to the app binary, nothing for a lone launcher.
func TestCLIScript(t *testing.T) {
	d := t.TempDir()
	app := filepath.Join(d, "ZCode.exe")
	if err := os.WriteFile(app, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if had := scriptCLI(app); had != "" {
		t.Errorf("scriptCLI sans resources : %q, attendu \"\"", had)
	}
	script := filepath.Join(d, "resources", "glm", "zcode.cjs")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if had := scriptCLI(app); had != script {
		t.Errorf("scriptCLI avec resources : %q, attendu %q", had, script)
	}
}

// scopeCondition: the refusal "ported on Linux and Windows only" outside both, and
// acceptance as soon as the machine supports spawning and the binary exists.
func TestScopeCondition(t *testing.T) {
	inst := &contract.Installation{Binary: `C:\P\ZCode.exe`}
	if r := scopeCondition(&windowsTrialMachine{}, inst); r != "ZCode spawning is supported on Linux and Windows only (tested there only)" {
		t.Errorf("refus non porté : %q", r)
	}
	if r := scopeCondition(&windowsTrialMachine{proven: true}, inst); r != "" {
		t.Errorf("windows éprouvé : %q, attendu \"\"", r)
	}
	if r := scopeCondition(&windowsTrialMachine{proven: true}, nil); r == "" {
		t.Error("sans installation : accepté, attendu un refus binaire")
	}
}

// ReVersionCLI: the app output mixes timings ("46ms", measured on a Windows
// machine) — only dotted versions count.
func TestCLIVersionRe(t *testing.T) {
	for _, cases := range []struct {
		s        string
		expected bool
	}{
		{"0.17.0", true},
		{"0.16.9", true},
		{"46ms", false},
		{"56ms", false},
		{"2", false},
	} {
		if had := ReVersionCLI.MatchString(cases.s); had != cases.expected {
			t.Errorf("ReVersionCLI(%q) : %v, attendu %v", cases.s, had, cases.expected)
		}
	}
}
